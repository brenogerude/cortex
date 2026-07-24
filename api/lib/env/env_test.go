package env

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadParsesAndShellWins(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	os.WriteFile(p, []byte("# comment\n\nSKIP_AUTH=true\nAPI_ADDR=\"127.0.0.1:9000\"\n"), 0o600)
	os.Setenv("SKIP_AUTH", "false") // shell wins
	defer os.Unsetenv("SKIP_AUTH")
	defer os.Unsetenv("API_ADDR")
	if err := Load(p); err != nil {
		t.Fatal(err)
	}
	if Bool("SKIP_AUTH") {
		t.Fatal("shell env must win over .env")
	}
	if String("API_ADDR", "") != "127.0.0.1:9000" {
		t.Fatal("quoted value not parsed")
	}
}

func TestLoadMissingFileOK(t *testing.T) {
	if err := Load(filepath.Join(t.TempDir(), "nope")); err != nil {
		t.Fatal("missing .env must not error")
	}
}
