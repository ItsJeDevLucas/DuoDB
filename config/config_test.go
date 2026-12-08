package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadFileAndEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "duodb.toml")
	os.WriteFile(path, []byte(`
[storage]
dir = "/var/lib/lh"
sync = "batch"

[collections.sessions]
default_ttl_seconds = 3600
`), 0o644)
	t.Setenv("DUODB_MYSQL_ADDR", "0.0.0.0:3306")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Storage.Dir != "/var/lib/lh" || cfg.Storage.Sync != SyncBatch {
		t.Fatalf("file not applied: %+v", cfg.Storage)
	}
	if cfg.Server.MySQL.Addr != "0.0.0.0:3306" {
		t.Fatal("env not applied")
	}
	if cfg.Server.HTTP.Addr != "127.0.0.1:8090" {
		t.Fatal("default lost")
	}
	if cfg.Collections["sessions"].DefaultTTLSeconds != 3600 {
		t.Fatal("collection override lost")
	}
}

func TestRejectsUnknownAndInvalid(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "a.toml")
	os.WriteFile(bad, []byte("[storage]\nsynk = \"always\"\n"), 0o644)
	if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), "storage.synk") {
		t.Fatalf("want unknown key error, got %v", err)
	}
	inv := filepath.Join(dir, "b.toml")
	os.WriteFile(inv, []byte("[storage]\nsync = \"sometimes\"\n"), 0o644)
	if _, err := Load(inv); err == nil {
		t.Fatal("want invalid sync error")
	}
}
