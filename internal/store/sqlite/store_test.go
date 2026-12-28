package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"kino/migrations"
)

func TestStorePersistsMigrationsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "kino.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("database permissions = %o, want 600", info.Mode().Perm())
	}
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatalf("migration after reopen: %v", err)
	}
	var foreignKeys int
	if err := store.DB.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Fatal("SQLite foreign keys are not enabled")
	}
}
