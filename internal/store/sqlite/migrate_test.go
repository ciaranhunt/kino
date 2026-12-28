package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"kino/migrations"
)

func TestMigrateAppliesEmbeddedMigrationsIdempotently(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatalf("second migration run: %v", err)
	}
	var count int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 6 {
		t.Fatalf("expected 6 migration records, got %d", count)
	}
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('users', 'libraries', 'media_items', 'media_files', 'user_library_grants', 'playback_progress', 'scans', 'emby_server', 'emby_sessions')").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 9 {
		t.Fatalf("expected 9 application tables, got %d", count)
	}
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM pragma_table_info('media_items') WHERE name='artwork_path'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("artwork_path migration missing: count=%d err=%v", count, err)
	}
}

func TestMigrateRejectsInvalidFilename(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	fsys := fstest.MapFS{"bad.sql": &fstest.MapFile{Data: []byte("SELECT 1")}}
	if err := Migrate(context.Background(), store.DB, fsys); err == nil {
		t.Fatal("expected invalid filename to fail")
	}
}

func TestMigrateRollsBackFailedMigration(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	fsys := fstest.MapFS{"0001_broken.sql": &fstest.MapFile{Data: []byte("CREATE TABLE partial(id INTEGER); THIS IS INVALID;")}}
	if err := Migrate(context.Background(), store.DB, fsys); err == nil {
		t.Fatal("expected migration syntax error")
	}
	var count int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("failed migration was recorded: %d", count)
	}
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE name='partial'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("failed migration left partial schema")
	}
}

func TestMigrateRejectsLedgerEntriesWithoutSourceMigration(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	first := fstest.MapFS{"0001_first.sql": &fstest.MapFile{Data: []byte("CREATE TABLE first_table(id INTEGER);")}}
	if err := Migrate(context.Background(), store.DB, first); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(context.Background(), store.DB, fstest.MapFS{}); err == nil {
		t.Fatal("expected missing applied migration source to fail")
	}
}

func TestMigrateUpgradesExistingDatabaseAndPreservesData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kino.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	partial := fstest.MapFS{}
	for _, name := range []string{"0001_users_libraries.sql", "0002_media_catalog.sql", "0003_access_progress_scans.sql"} {
		data, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		partial[name] = &fstest.MapFile{Data: data}
	}
	if err := Migrate(context.Background(), store.DB, partial); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := store.DB.Exec("INSERT INTO users(id,name,password_hash,role,enabled,created_at,updated_at) VALUES('admin','admin','stored-hash','administrator',1,?,?)", stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec("INSERT INTO libraries(id,name,type,root_path,enabled,created_at,updated_at) VALUES('movies','Movies','movies','/srv/movies',1,?,?)", stamp, stamp); err != nil {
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
		t.Fatalf("upgrade migrations: %v", err)
	}
	var users, libraries, migrationsApplied int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM users WHERE id='admin' AND password_hash='stored-hash'").Scan(&users); err != nil || users != 1 {
		t.Fatalf("preserved user count=%d err=%v", users, err)
	}
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM libraries WHERE id='movies' AND root_path='/srv/movies'").Scan(&libraries); err != nil || libraries != 1 {
		t.Fatalf("preserved library count=%d err=%v", libraries, err)
	}
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&migrationsApplied); err != nil || migrationsApplied != 6 {
		t.Fatalf("migration count=%d err=%v", migrationsApplied, err)
	}
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM pragma_table_info('media_items') WHERE name='artwork_path'").Scan(&migrationsApplied); err != nil || migrationsApplied != 1 {
		t.Fatalf("artwork_path column count=%d err=%v", migrationsApplied, err)
	}
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='users_one_administrator'").Scan(&migrationsApplied); err != nil || migrationsApplied != 1 {
		t.Fatalf("administrator index count=%d err=%v", migrationsApplied, err)
	}
}
