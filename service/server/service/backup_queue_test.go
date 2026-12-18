package service

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/db"
	"github.com/v2rayA/v2rayA/db/configure"
)

func TestRetentionOnlyRemovesManagedBackups(t *testing.T) {
	resetConfigDB(t)
	env := conf.GetEnvironmentConfig()
	orig := env.Config
	env.Config = t.TempDir()
	t.Cleanup(func() { env.Config = orig })
	dir := backupDir()
	mustSave(t, os.MkdirAll(dir, 0700))
	for _, name := range []string{"notes.txt", "snapshot.db", "v2raya-backup-20240231-000000.000000.db"} {
		mustSave(t, os.WriteFile(filepath.Join(dir, name), []byte("mine"), 0600))
	}
	// All candidates have the same second and a future timestamp. Protect
	// the just-created backup even if the clock moved backwards.
	when := time.Now().Add(time.Hour).Truncate(time.Second)
	for i := range backupKeep {
		stamp := when.Add(time.Duration(i) * time.Millisecond)
		path := filepath.Join(dir, "v2raya-backup-"+stamp.Format("20060102-150405.000000")+".db")
		mustSave(t, os.WriteFile(path, []byte("test"), 0600))
		mustSave(t, os.Chtimes(path, stamp, stamp))
	}
	item, err := CreateBackup()
	mustSave(t, err)
	if !strings.HasPrefix(item.Name, "v2raya-backup-") {
		t.Fatalf("unexpected backup name %q", item.Name)
	}
	items, err := ListBackups()
	mustSave(t, err)
	if len(items) != backupKeep || items[backupKeep-1].Name != item.Name {
		t.Fatalf("retained backups: %+v", items)
	}
	if _, err := os.Stat(filepath.Join(dir, backupName(when))); !os.IsNotExist(err) {
		t.Fatal("oldest backup was not rotated")
	}
	files, err := os.ReadDir(dir)
	mustSave(t, err)
	if len(files) != backupKeep+3 {
		t.Fatalf("unmanaged files were pruned: %v", files)
	}
}

func TestAutoBackupCoalescesAndRetriesAfterFailure(t *testing.T) {
	q := &backupQueue{interval: time.Hour}
	defer q.schedule(nil)
	events := make(chan string, 4)
	save := func(label string, err error) func() error {
		return func() error { events <- label; return err }
	}
	receive := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("backup %q did not run", want)
		}
	}
	q.schedule(save("failed", errors.New("simulated failure")))
	receive("failed")
	q.schedule(save("retry", nil))
	receive("retry")
	q.schedule(save("intermediate", nil))
	q.schedule(save("last", nil))
	q.mu.Lock()
	if q.timer == nil || q.lastSuccess.IsZero() {
		q.mu.Unlock()
		t.Fatal("missing trailing backup timer")
	}
	q.timer.Reset(0) // expire the cooldown without waiting for wall time
	q.mu.Unlock()
	receive("last")
	q.schedule(save("disabled", nil))
	q.schedule(nil)
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.timer != nil || q.pending != nil || len(events) != 0 {
		t.Fatal("disabling auto backups must cancel pending work")
	}
}

func TestRestoreChecksSchemaAndRollsBackFailedFirstOpen(t *testing.T) {
	for _, phase := range []string{"preflight", "first open"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			live := filepath.Join(dir, "v2raya.db")
			restoreFixture(t, live, "original")
			stage := stageRestore(t, dir)
			restoreFixture(t, stage, "replacement")
			breakSchema := func(path string) {
				d, err := db.OpenStandalone(path)
				mustSave(t, err)
				_, err = d.Exec("DROP INDEX servers_subscription_position; ALTER TABLE servers RENAME COLUMN sub_id TO subscription_id")
				mustSave(t, err)
				mustSave(t, d.Close())
			}
			if phase == "preflight" {
				breakSchema(stage)
			}
			swapped := false
			err := applyPendingRestoreFiles(dir, func(from, to string) error {
				if err := os.Rename(from, to); err != nil {
					return err
				}
				if from == stage && to == live {
					swapped = true
					if phase == "first open" {
						breakSchema(live)
					}
				}
				return nil
			})
			if err == nil || swapped != (phase == "first open") || restoreValue(t, live) != "original" {
				t.Fatalf("swapped=%v, err=%v", swapped, err)
			}
		})
	}
}

func TestUnconfirmedSubscriptionSurvivesReopen(t *testing.T) {
	automaticBackups.schedule(nil)
	mustSave(t, db.Close())
	env := conf.GetEnvironmentConfig()
	old := env.Config
	env.Config = t.TempDir()
	defer func() {
		automaticBackups.schedule(nil)
		err := db.Close()
		env.Config = old
		mustSave(t, err)
	}()
	resetConfigDB(t)
	mustSave(t, configure.AppendSubscriptions([]*configure.SubscriptionRaw{
		{Address: "https://one.invalid"}, {Address: "https://two.invalid"},
	}))
	id := configure.GetSubscription(1).DatabaseID
	mustSave(t, db.Set(activationBucket, strconv.FormatInt(id, 10), true))
	mustSave(t, db.Close())
	blocked := func() {
		t.Helper()
		if _, err := CreateBackup(); !errors.Is(err, errBackupUnconfirmed) {
			t.Fatalf("unexpected backup result: %v", err)
		}
	}
	blocked()
	// Removing an unrelated source changes positions, never confirmation.
	removeFirst := []*configure.Which{{TYPE: configure.SubscriptionType, ID: 1}}
	mustSave(t, DeleteWhich(removeFirst))
	blocked()
	mustSave(t, DeleteWhich(removeFirst))
	if _, err := CreateBackup(); err != nil {
		t.Fatal(err)
	}
}

func TestDrainingBackupWaitsForPublicationBeforeClosing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")
	restoreFixture(t, path, "source")
	database, err := db.OpenStandalone(path)
	mustSave(t, err)
	defer database.Close()
	var q backupQueue
	entered, saved := make(chan struct{}), make(chan error, 1)
	backupPublication.Lock()
	var release sync.Once
	defer release.Do(backupPublication.Unlock)
	q.schedule(func() error {
		close(entered)
		backupPublication.RLock()
		defer backupPublication.RUnlock()
		_, err := createBackup(database, filepath.Join(dir, "snapshots"))
		saved <- err
		return err
	})
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("backup timer did not run")
	}
	closed := make(chan error, 1)
	go func() {
		q.mu.Lock()
		q.runLocked()
		q.mu.Unlock()
		closed <- database.Close()
	}()
	select {
	case <-closed:
		t.Fatal("closed the database before the queued backup finished")
	case <-time.After(50 * time.Millisecond):
	}
	release.Do(backupPublication.Unlock)
	select {
	case err := <-closed:
		mustSave(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("backup and close deadlocked")
	}
	mustSave(t, <-saved)
}
