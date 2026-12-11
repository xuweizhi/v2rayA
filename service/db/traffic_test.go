package db

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func openTestTraffic(t *testing.T) (*sql.DB, *trafficRecorder) {
	t.Helper()
	database, err := OpenStandalone(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	database.SetMaxOpenConns(1)
	if err := InitSchema(database); err != nil {
		t.Fatal(err)
	}
	h := new(trafficRecorder)
	if err := h.Start(database); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Stop(); err != nil {
			t.Error(err)
		}
	})
	return database, h
}

func TestHistorySamplesAndRetry(t *testing.T) {
	database, h := openTestTraffic(t)
	boundary := time.Now().UTC().Truncate(time.Hour)
	start := boundary.Add(-250 * time.Millisecond)
	end := boundary.Add(750 * time.Millisecond)
	w, err := h.Window(end, historyHours)
	if err != nil || w.Enabled || len(w.Buckets) != historyHours {
		t.Fatalf("new window = %+v, err %v", w, err)
	}
	if err := h.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	// A sample which straddles enabling cannot count previously disabled time.
	h.Record(start, end, 100, 100)
	h.mu.Lock()
	h.enabledSince = start
	h.mu.Unlock()
	h.Record(start, end, 7, 15)
	h.Record(end, end.Add(time.Second), 0, 0)
	h.Record(end.Add(time.Second), end.Add(time.Minute), 999, 999)
	w, err = h.Window(end.Add(time.Minute), 24)
	if err != nil {
		t.Fatal(err)
	}
	a, b := w.Buckets[22], w.Buckets[23]
	if w.UploadBytes != 7 || w.DownloadBytes != 15 || a.UploadBytes != 1 || a.DownloadBytes != 3 || a.ObservedMs != 250 ||
		b.UploadBytes != 6 || b.DownloadBytes != 12 || b.ObservedMs != 1750 || w.Buckets[21].ObservedMs != 0 {
		t.Fatalf("wrong hour split or coverage: %+v / %+v total %d/%d", a, b, w.UploadBytes, w.DownloadBytes)
	}
	// Fail in the same transaction that would have disabled history.
	if _, err := database.Exec("CREATE TRIGGER broken BEFORE INSERT ON traffic_hourly BEGIN SELECT RAISE(ABORT, 'injected failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err := h.SetEnabled(false); err == nil {
		t.Fatal("expected persistence failure")
	}
	w, err = h.Window(end, 24)
	if err != nil || !w.Enabled || w.DownloadBytes != 15 {
		t.Fatalf("failed write changed the window %+v, %v", w, err)
	}
	if err := h.Stop(); err == nil || !h.Running() {
		t.Fatalf("failed shutdown lost recorder: running=%v err=%v", h.Running(), err)
	}
	// The failed re-exec recovery path calls Start even if Close kept the
	// original database. This must retain the buffered values.
	if err := h.Start(database); err != nil {
		t.Fatal(err)
	}
	w, err = h.Window(end, 24)
	if err != nil || !w.Enabled || w.UploadBytes != 7 || w.DownloadBytes != 15 {
		t.Fatalf("failed shutdown lost pending data: %+v err=%v", w, err)
	}

	if _, err := database.Exec("DROP TRIGGER broken"); err != nil {
		t.Fatal(err)
	}
	if err := h.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	h.Record(start, end, 57, 79)
	if err := h.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(database); err != nil {
		t.Fatal(err)
	}
	w, err = h.Window(end, 24)
	if err != nil || w.Enabled || w.UploadBytes != 7 || w.DownloadBytes != 15 {
		t.Fatalf("restore after retry: %+v / %v", w, err)
	}

	if err := h.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h.Record(now, now.Add(time.Second), 4, 3)
	if err := h.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(database); err != nil {
		t.Fatal(err)
	}
	w, err = h.Window(now.Add(time.Second), 24)
	if err != nil || !w.Enabled || w.UploadBytes != 11 || w.DownloadBytes != 18 {
		t.Fatalf("restart in the same hour lost old totals: %+v, %v", w, err)
	}
}

// Replay a day on SQLite with the production batch interval and count actual
// row writes. Exhausting a 7-day retention window does not require sleeping.
func TestHistoryDailyStorage(t *testing.T) {
	database, h := openTestTraffic(t)
	if err := h.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`CREATE TABLE writes(n INTEGER); INSERT INTO writes VALUES(0);
		CREATE TRIGGER count_insert AFTER INSERT ON traffic_hourly BEGIN UPDATE writes SET n=n+1; END;
		CREATE TRIGGER count_update AFTER UPDATE ON traffic_hourly BEGIN UPDATE writes SET n=n+1; END;`); err != nil {
		t.Fatal(err)
	}
	var pageSize, pagesBefore, pagesAfter int
	pragma := func(q string, dst *int) {
		t.Helper()
		if err := database.QueryRow(q).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	pragma("PRAGMA page_size", &pageSize)
	pragma("PRAGMA page_count", &pagesBefore)
	start := time.Now().UTC().Truncate(time.Hour).Add(-24 * time.Hour)
	h.mu.Lock()
	h.enabledSince = start
	h.mu.Unlock()
	for i := 0; i < 24*3600; i++ {
		from := start.Add(time.Duration(i) * time.Second)
		to := from.Add(time.Second)
		h.Record(from, to, 1, 2)
		if to.Sub(start)%historyFlushInterval == 0 {
			h.writer.Lock()
			err := h.flush(to, nil)
			h.writer.Unlock()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	var rows, writes, up, down, observed int
	if err := database.QueryRow("SELECT count(*), sum(upload_bytes), sum(download_bytes), sum(observed_ms) FROM traffic_hourly").Scan(&rows, &up, &down, &observed); err != nil {
		t.Fatal(err)
	}
	pragma("SELECT n FROM writes", &writes)
	pragma("PRAGMA page_count", &pagesAfter)
	t.Logf("replayed 24h of one-second observations: %d hourly row writes, %d rows, %d bytes additional database pages", writes, rows, (pagesAfter-pagesBefore)*pageSize)
	if writes != 288 || rows != 24 || up != 86400 || down != 172800 || observed != 86400000 {
		t.Fatalf("unexpected 24h storage: writes=%d hours=%d bytes=%d/%d coverage=%d", writes, rows, up, down, observed)
	}
	h.writer.Lock()
	err := h.flush(start.Add(8*24*time.Hour), nil)
	h.writer.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	pragma("SELECT count(*) FROM traffic_hourly", &rows)
	if rows != 0 {
		t.Fatalf("expired rows retained: %d", rows)
	}
}
