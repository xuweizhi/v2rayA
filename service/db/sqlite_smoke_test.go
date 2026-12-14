package db

import (
	"path/filepath"
	"testing"
)

// Cross builds can link successfully without a usable SQLite driver.
// Run this test under the target architecture in the release workflow.
func TestSQLiteDriverReadWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "smoke.db")
	db, err := OpenStandalone(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := initializeSQLite(db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO system_config (key, value) VALUES (?, ?)", "smoke", `["ok"]`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStandalone(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var value string
	if err := reopened.QueryRow("SELECT json_extract(value, '$[0]') FROM system_config WHERE key = 'smoke'").Scan(&value); err != nil || value != "ok" {
		t.Fatalf("read back %q, err = %v", value, err)
	}
}
