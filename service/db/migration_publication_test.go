package db

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConcurrentMigrationPublication(t *testing.T) {
	for _, previousAttempt := range []bool{false, true} {
		dir := t.TempDir()
		path := filepath.Join(dir, "v2raya.db")
		if previousAttempt {
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		var stages []string
		for _, value := range []string{"first", "second"} {
			stage := filepath.Join(dir, value)
			database, err := createSQLiteDB(stage)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := database.Exec("INSERT INTO system_config(key,value) VALUES (?,?)", value, value); err != nil {
				t.Fatal(err)
			}
			if err := database.Close(); err != nil {
				t.Fatal(err)
			}
			stages = append(stages, stage)
		}
		errors := make(chan error, len(stages))
		for _, stage := range stages {
			go func() { errors <- publishMigration(stage, path) }()
		}
		for range stages {
			if err := <-errors; err != nil {
				t.Fatal(err)
			}
		}
		published, err := OpenStandalone(path)
		if err != nil {
			t.Fatal(err)
		}
		var count int
		if err := published.QueryRow("SELECT COUNT(*) FROM system_config").Scan(&count); err != nil || count != 1 {
			t.Fatalf("expected one verified database, got %d rows: %v", count, err)
		}
		if _, err := published.Exec("INSERT INTO system_config(key,value) VALUES ('new','active')"); err != nil {
			t.Fatal(err)
		}
		if err := publishMigration(stages[1], path); err != nil {
			t.Fatal(err)
		}
		if err := published.QueryRow("SELECT COUNT(*) FROM system_config WHERE key='new'").Scan(&count); err != nil || count != 1 {
			t.Fatalf("retry replaced active SQLite data: %v", err)
		}
		published.Close()
	}
}

func TestMigrationKeepsExistingTrafficHistory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v2raya.db")
	stage := filepath.Join(dir, "incoming.db")
	existing, err := createSQLiteDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer existing.Close()
	incoming, err := createSQLiteDB(stage)
	if err != nil {
		t.Fatal(err)
	}
	defer incoming.Close()
	if _, err := existing.Exec("INSERT INTO traffic_hourly VALUES(3600,17,34,1000)"); err != nil {
		t.Fatal(err)
	}
	if _, err := incoming.Exec("INSERT INTO system_config VALUES('incoming','true')"); err != nil {
		t.Fatal(err)
	}
	if ok, err := sqliteHoldsData(path); err != nil || !ok {
		t.Fatalf("history-only database reported empty: %v", err)
	}
	if err := publishMigration(stage, path); err != nil {
		t.Fatal(err)
	}
	var up, configs int
	if err := existing.QueryRow("SELECT upload_bytes,(SELECT count(*) FROM system_config) FROM traffic_hourly WHERE hour_start=3600").Scan(&up, &configs); err != nil || up != 17 || configs != 0 {
		t.Fatalf("migration overwrote existing history: up=%d, configs=%d: %v", up, configs, err)
	}
}
