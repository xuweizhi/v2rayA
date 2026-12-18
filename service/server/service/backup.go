package service

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

// backupKeep is the number of automatic backups to retain.
const backupKeep = 5
const backupPrefix = "v2raya-backup-"
const backupTimestamp = "20060102-150405.000000"

func backupName(t time.Time) string {
	return backupPrefix + t.Format(backupTimestamp) + ".db"
}

// backupMinInterval is the minimum interval between two automatic backups.
const backupMinInterval = 10 * time.Minute

type BackupItem struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	ModTime  int64  `json:"modTime"`
	modified time.Time
}

var backupMu sync.Mutex
var automaticBackups = backupQueue{interval: backupMinInterval}

// The database commit and any compensating write are two transactions.
// Keep a snapshot out of the interval between them. The publication side
// must release this lock BEFORE scheduling a backup (the timer holds q.mu).
var backupPublication sync.RWMutex

const activationBucket = "subscription-pending"

var errBackupUnconfirmed = errors.New("cannot back up an unconfirmed subscription, refresh or remove it first")

// backupDir returns the directory that stores backups.
func backupDir() string {
	return filepath.Join(conf.GetEnvironmentConfig().Config, "backups")
}

// CreateBackup snapshots the current database into the backups directory and
// prunes old backups beyond the retention limit.
func CreateBackup() (BackupItem, error) {
	// In particular, a synchronous start hook may itself ask for a backup.
	// Waiting here would deadlock that hook with the activation it controls.
	if !backupPublication.TryRLock() {
		return BackupItem{}, errors.New("subscription publication in progress, retry backup later")
	}
	defer backupPublication.RUnlock()
	return createBackup(db.GetDB(), backupDir())
}

// Callers hold the read side of backupPublication while taking the snapshot.
func createBackup(database *sql.DB, dir string) (item BackupItem, err error) {
	// Read the marker from the same database as VACUUM, even after a
	// restart. Removed subscriptions have no rows to protect.
	var pending bool
	if err = database.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM subscriptions s JOIN system_config c ON c.key = ? || s.id
		WHERE c.value='true')`, activationBucket+":").Scan(&pending); err != nil {
		return item, err
	}
	if pending {
		return item, errBackupUnconfirmed
	}
	backupMu.Lock()
	defer backupMu.Unlock()

	if err = os.MkdirAll(dir, os.ModeDir|0750); err != nil {
		return item, fmt.Errorf("failed to create backup directory: %w", err)
	}
	name := backupName(time.Now())
	path := filepath.Join(dir, name)
	// Reserve the destination with private permissions before SQLite opens
	// it. VACUUM INTO accepts an existing empty file.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return item, err
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(path)
		return item, err
	}
	if _, err = database.Exec("VACUUM INTO ?", path); err != nil {
		_ = os.Remove(path)
		return item, fmt.Errorf("failed to backup database: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return item, err
	}
	item = BackupItem{Name: name, Size: info.Size(), ModTime: info.ModTime().Unix()}
	pruneBackups(dir, name)
	return item, nil
}

// pruneBackups removes the oldest automatic backups beyond backupKeep.
func pruneBackups(dir, protected string) {
	items, err := listBackups(dir)
	if err != nil {
		log.Warn("listing backups for retention: %v", err)
		return
	}
	// A clock adjustment must never cause the file just returned to be removed.
	remaining := len(items)
	for i := len(items) - 1; i >= 0 && remaining > backupKeep; i-- {
		name := items[i].Name
		if name == protected {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			log.Warn("pruning backup %s: %v", name, err)
			continue
		}
		remaining--
		log.Info("pruned old backup %v", name)
	}
}

// A change during the cooldown needs one more snapshot even if the user never
// saves again. Serialize the timer, disabling, and shutdown with the snapshot
// so a callback cannot reopen a closed database or write to a new profile.
type backupQueue struct {
	mu          sync.Mutex
	interval    time.Duration
	lastSuccess time.Time
	timer       *time.Timer
	pending     func() error
}

func (q *backupQueue) schedule(save func() error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = save
	if save == nil {
		q.stopLocked()
		q.lastSuccess = time.Time{}
		return
	}
	if q.timer != nil {
		return
	}
	delay := time.Until(q.lastSuccess.Add(q.interval))
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.timer == timer {
			q.runLocked()
		}
	})
	q.timer = timer
}

func (q *backupQueue) stopLocked() {
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
}

func (q *backupQueue) runLocked() {
	q.stopLocked()
	if q.pending == nil {
		return
	}
	save := q.pending
	q.pending = nil
	if err := save(); err != nil {
		log.Warn("AutoBackup: %v", err)
		return
	}
	q.lastSuccess = time.Now()
}

// AutoBackup is called only after a configuration change has committed.
func AutoBackup() {
	if !configure.GetSettingNotNil().AutoBackup {
		automaticBackups.schedule(nil)
		return
	}
	database, dir := db.GetDB(), backupDir()
	automaticBackups.schedule(func() error {
		// A previously queued change still deserves a backup after rollback.
		backupPublication.RLock()
		defer backupPublication.RUnlock()
		_, err := createBackup(database, dir)
		return err
	})
}

// FlushAutoBackup drains the last change before the database is closed.
func FlushAutoBackup() {
	automaticBackups.mu.Lock()
	defer automaticBackups.mu.Unlock()
	automaticBackups.runLocked()
}

// ListBackups returns the available backups ordered by time descending.
func ListBackups() ([]BackupItem, error) {
	// VACUUM writes into a reserved name. Do not advertise it until the
	// snapshot has completed or the failed output has been removed.
	backupMu.Lock()
	defer backupMu.Unlock()
	return listBackups(backupDir())
}

func listBackups(dir string) (items []BackupItem, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupItem{}, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		// Only files with the exact name generated by CreateBackup belong
		// to automatic retention. A user may store other snapshots here.
		stampText, ok := strings.CutPrefix(entry.Name(), backupPrefix)
		if !ok {
			continue
		}
		stamp, err := time.Parse(backupTimestamp, strings.TrimSuffix(stampText, ".db"))
		if err != nil || backupName(stamp) != entry.Name() {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		items = append(items, BackupItem{
			Name:     entry.Name(),
			Size:     info.Size(),
			ModTime:  info.ModTime().Unix(),
			modified: info.ModTime(),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].modified.Equal(items[j].modified) {
			return items[i].Name > items[j].Name
		}
		return items[i].modified.After(items[j].modified)
	})
	return items, nil
}

func isValidBackupName(name string) bool {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return false
	}
	if strings.ContainsAny(name, "/\\\x00\r\n") {
		return false
	}
	return true
}

// OpenBackup opens a regular file inside the backup directory. Keep using the
// checked handle for the entire download or restore, even if the name changes.
func OpenBackup(name string) (*os.File, error) {
	backupMu.Lock()
	defer backupMu.Unlock()
	if !isValidBackupName(name) {
		return nil, fmt.Errorf("invalid backup name")
	}
	root, err := os.OpenRoot(backupDir())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid backup file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	stat, err := f.Stat()
	if err != nil || !os.SameFile(info, stat) {
		f.Close()
		return nil, fmt.Errorf("backup changed while opening")
	}
	return f, nil
}

// BackupPath returns the path of a current regular backup. Consumers that
// need its contents should use OpenBackup to retain the checked descriptor.
func BackupPath(name string) (string, error) {
	file, err := OpenBackup(name)
	if err != nil {
		return "", err
	}
	return filepath.Join(backupDir(), name), file.Close()
}
