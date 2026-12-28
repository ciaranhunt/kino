package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewNormalizesDatabasePath(t *testing.T) {
	cfg, err := New("127.0.0.1:8090", "./data/kino.sqlite", []byte(strings.Repeat("x", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cfg.DatabasePath, "/") {
		t.Fatalf("database path was not made absolute: %q", cfg.DatabasePath)
	}
}

func TestNewRejectsWeakSessionSecret(t *testing.T) {
	if _, err := New("127.0.0.1:8090", ":memory:", []byte("too-short"), false); err == nil {
		t.Fatal("expected a weak session secret to be rejected")
	}
}

func TestNewAllowsMemoryDatabase(t *testing.T) {
	cfg, err := New("127.0.0.1:8090", ":memory:", []byte(strings.Repeat("x", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabasePath != ":memory:" {
		t.Fatalf("unexpected database path: %q", cfg.DatabasePath)
	}
}

func TestLoadReadsEnvironmentAndRejectsInvalidBoolean(t *testing.T) {
	t.Setenv("KINO_LISTEN_ADDR", "127.0.0.1:18090")
	t.Setenv("KINO_DATABASE", ":memory:")
	t.Setenv("KINO_SESSION_SECRET", strings.Repeat("s", 32))
	t.Setenv("KINO_SECURE_COOKIES", "true")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != "127.0.0.1:18090" || cfg.DatabasePath != ":memory:" || !cfg.SecureCookies {
		t.Fatalf("unexpected config: %#v", cfg)
	}
	t.Setenv("KINO_SECURE_COOKIES", "sometimes")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid boolean to fail")
	}
}

func TestNormalizeMediaRootResolvesDirectory(t *testing.T) {
	root := t.TempDir()
	path, err := NormalizeMediaRoot(filepath.Join(root, "."))
	if err != nil {
		t.Fatal(err)
	}
	if path != root {
		t.Fatalf("normalized root = %q, want %q", path, root)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NormalizeMediaRoot(file); err == nil {
		t.Fatal("expected a file to be rejected as media root")
	}
	if _, err := NormalizeMediaRoot(filepath.Join(root, "missing")); err == nil {
		t.Fatal("expected a missing media root to be rejected")
	}
}
