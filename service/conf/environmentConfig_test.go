package conf

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigPathPreservesDotsAndWarnsAboutOldDatabase(t *testing.T) {
	var warning bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&warning)
	t.Cleanup(func() { log.SetOutput(previous) })

	parent := t.TempDir()
	dotted := filepath.Join(parent, "my.settings")
	legacy := filepath.Join(parent, "my_settings")
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	dbName := "v2raya.db"
	if err := os.WriteFile(filepath.Join(legacy, dbName), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := cleanConfigDir(dotted); got != dotted || !strings.Contains(warning.String(), "--config") {
		t.Fatalf("path = %q, warning = %q", got, warning.String())
	}
	warning.Reset()
	if err := os.Mkdir(dotted, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dotted, dbName), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dotted, legacy, parent + string(filepath.Separator) + ".", "."} {
		if got := cleanConfigDir(path); got != filepath.Clean(path) || warning.Len() > 0 {
			t.Fatalf("path %q became %q, warning = %q", path, got, warning.String())
		}
	}
}
