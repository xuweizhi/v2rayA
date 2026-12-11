package db

import (
	"database/sql"
	"errors"
	"maps"
	"strconv"
	"sync"
	"time"

	"github.com/v2rayA/v2rayA/pkg/util/log"
)

const (
	historyHours         = 7 * 24
	historyHourSeconds   = int64(time.Hour / time.Second)
	historyFlushInterval = 5 * time.Minute
	historyMaxGap        = 5 * time.Second
	historySettingKey    = "system:trafficHistoryEnabled"
)

// TrafficHistory receives intervals exclusively from the active main core.
var TrafficHistory trafficRecorder

type TrafficHour struct {
	HourStart     int64 `json:"hourStart"`
	UploadBytes   int64 `json:"uploadBytes"`
	DownloadBytes int64 `json:"downloadBytes"`
	ObservedMs    int64 `json:"observedMs"`
}

type TrafficWindow struct {
	Enabled       bool          `json:"enabled"`
	AsOf          int64         `json:"asOf"`
	BucketSeconds int64         `json:"bucketSeconds"`
	Buckets       []TrafficHour `json:"buckets"`
	UploadBytes   int64         `json:"uploadBytes"`
	DownloadBytes int64         `json:"downloadBytes"`
}

type trafficRecorder struct {
	lifecycle    sync.Mutex // serialize startup/shutdown, including waiting for the writer
	writer       sync.Mutex // only one database transaction at a time
	mu           sync.Mutex // protects sampling/window state; never held during SQL
	database     *sql.DB
	stop, done   chan struct{}
	ready        bool
	enabled      bool
	enabledSince time.Time
	hours        map[int64]TrafficHour
	dirty        map[int64]TrafficHour
	lastPruned   int64
}

func trafficHour(now time.Time) int64 { return now.UTC().Truncate(time.Hour).Unix() }

func (h *trafficRecorder) Start(database *sql.DB) error {
	h.lifecycle.Lock()
	defer h.lifecycle.Unlock()
	if h.stop != nil {
		return nil
	}
	h.writer.Lock()
	defer h.writer.Unlock()
	now := time.Now()
	hour := trafficHour(now)
	first := hour - (historyHours-1)*historyHourSeconds
	var enabled bool
	err := database.QueryRow("SELECT value FROM system_config WHERE key = ?", historySettingKey).Scan(&enabled)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := database.Exec("DELETE FROM traffic_hourly WHERE hour_start < ? OR hour_start > ?", first, hour); err != nil {
		return err
	}
	rows, err := database.Query("SELECT hour_start, upload_bytes, download_bytes, observed_ms FROM traffic_hourly")
	if err != nil {
		return err
	}
	defer rows.Close()
	hours := make(map[int64]TrafficHour)
	for rows.Next() {
		var b TrafficHour
		if err := rows.Scan(&b.HourStart, &b.UploadBytes, &b.DownloadBytes, &b.ObservedMs); err != nil {
			return err
		}
		hours[b.HourStart] = b
	}
	if err := rows.Err(); err != nil {
		return err
	}

	h.mu.Lock()
	h.ready, h.enabled, h.enabledSince = true, enabled, now
	h.hours, h.dirty = hours, make(map[int64]TrafficHour)
	h.mu.Unlock()
	h.database, h.lastPruned = database, hour
	h.stop, h.done = make(chan struct{}), make(chan struct{})
	go h.runWriter(h.stop, h.done)
	return nil
}

func (h *trafficRecorder) runWriter(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	timer := time.NewTicker(historyFlushInterval)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
			h.writer.Lock()
			err := h.flush(time.Now(), nil)
			h.writer.Unlock()
			if err != nil {
				log.Warn("saving traffic history: %v", err)
			}
		}
	}
}

func (h *trafficRecorder) Stop() error {
	h.lifecycle.Lock()
	defer h.lifecycle.Unlock()
	if h.stop == nil {
		return nil
	}
	close(h.stop)
	<-h.done
	h.writer.Lock()
	defer h.writer.Unlock()
	h.mu.Lock()
	h.ready = false
	h.mu.Unlock()
	if err := h.flush(time.Now(), nil); err != nil {
		// A failed backup/restore shutdown can resume this database. Keep the
		// uncommitted hourly values available to the next checkpoint.
		h.mu.Lock()
		h.ready = true
		h.mu.Unlock()
		h.stop, h.done = make(chan struct{}), make(chan struct{})
		go h.runWriter(h.stop, h.done)
		return err
	}
	h.stop, h.done, h.database = nil, nil, nil
	return nil
}

// Running reports whether this database has an open history recorder.
func (h *trafficRecorder) Running() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ready
}

var errTrafficUnavailable = errors.New("traffic history unavailable")

func (h *trafficRecorder) SetEnabled(enabled bool) error {
	h.writer.Lock()
	defer h.writer.Unlock()
	h.mu.Lock()
	if !h.ready {
		h.mu.Unlock()
		return errTrafficUnavailable
	}
	if h.enabled == enabled {
		h.mu.Unlock()
		return nil
	}
	// Freeze the last enabled interval before snapshotting it for the same
	// transaction as the switch. A failed transition starts a fresh baseline.
	h.enabled = false
	h.mu.Unlock()
	err := h.flush(time.Now(), &enabled)
	h.mu.Lock()
	if err == nil {
		h.enabled = enabled
	} else {
		h.enabled = !enabled
	}
	h.enabledSince = time.Now()
	h.mu.Unlock()
	return err
}

// flush requires writer. Snapshot under the short sampling lock and keep
// absolute hourly values until their transaction has committed. Concurrent
// increments remain dirty, so even retrying a batch cannot double count.
func (h *trafficRecorder) flush(now time.Time, enabled *bool) error {
	hour := trafficHour(now)
	first := hour - (historyHours-1)*historyHourSeconds
	h.mu.Lock()
	for key := range h.hours {
		if key < first {
			delete(h.hours, key)
			delete(h.dirty, key)
		}
	}
	pending := maps.Clone(h.dirty)
	h.mu.Unlock()
	if len(pending) == 0 && enabled == nil && h.lastPruned == hour {
		return nil
	}
	tx, err := h.database.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if hour != h.lastPruned {
		if _, err := tx.Exec("DELETE FROM traffic_hourly WHERE hour_start < ?", first); err != nil {
			return err
		}
	}
	for _, b := range pending {
		_, err := tx.Exec(`INSERT INTO traffic_hourly(hour_start, upload_bytes, download_bytes, observed_ms) VALUES(?,?,?,?)
			ON CONFLICT(hour_start) DO UPDATE SET upload_bytes=excluded.upload_bytes, download_bytes=excluded.download_bytes, observed_ms=excluded.observed_ms`,
			b.HourStart, b.UploadBytes, b.DownloadBytes, b.ObservedMs)
		if err != nil {
			return err
		}
	}
	if enabled != nil {
		_, err := tx.Exec(`INSERT INTO system_config(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
			historySettingKey, strconv.FormatBool(*enabled))
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	h.lastPruned = hour
	h.mu.Lock()
	for key, b := range pending {
		if h.dirty[key] == b {
			delete(h.dirty, key)
		}
	}
	h.mu.Unlock()
	return nil
}

// Record receives only validated counter deltas between successive samples
// of a single core. A long pause may span a suspend/resume or an API outage.
func (h *trafficRecorder) Record(start, end time.Time, up, down int64) {
	first, last := start.UnixMilli(), end.UnixMilli()
	ms := last - first
	if ms <= 0 || ms > historyMaxGap.Milliseconds() || up < 0 || down < 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ready || !h.enabled || start.Before(h.enabledSince) {
		return
	}
	hour := trafficHour(start)
	next := (hour + historyHourSeconds) * 1000
	if next < last {
		before := next - first
		// Divide first to avoid overflowing int64 for a large counter delta.
		leftUp := (up/ms)*before + ((up%ms)*before)/ms
		leftDown := (down/ms)*before + ((down%ms)*before)/ms
		h.add(hour, leftUp, leftDown, before)
		h.add(hour+historyHourSeconds, up-leftUp, down-leftDown, ms-before)
		return
	}
	h.add(hour, up, down, ms)
}

func (h *trafficRecorder) add(hour, up, down, ms int64) {
	b := h.hours[hour]
	b.HourStart = hour
	b.UploadBytes += up
	b.DownloadBytes += down
	b.ObservedMs += ms
	h.hours[hour], h.dirty[hour] = b, b
}

func (h *trafficRecorder) Window(now time.Time, hours int) (TrafficWindow, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ready {
		return TrafficWindow{}, errTrafficUnavailable
	}
	if hours != 24 && hours != historyHours {
		return TrafficWindow{}, errors.New("unsupported traffic history range")
	}
	w := TrafficWindow{Enabled: h.enabled, AsOf: now.Unix(), BucketSeconds: historyHourSeconds, Buckets: make([]TrafficHour, hours)}
	first := trafficHour(now) - int64(hours-1)*historyHourSeconds
	for i := range w.Buckets {
		start := first + int64(i)*historyHourSeconds
		b := h.hours[start]
		b.HourStart = start
		w.Buckets[i] = b
		w.UploadBytes += b.UploadBytes
		w.DownloadBytes += b.DownloadBytes
	}
	return w, nil
}
