package app_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"kino/internal/app"
	"kino/internal/store/sqlite"
	"kino/migrations"
)

func TestProgressIsolationValidationAndRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "kino.db")
	store, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := sqlite.Migrate(ctx, store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	alice, err := sqlite.CreateFirstAdministrator(ctx, store.DB, "alice", "unused-hash")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := sqlite.CreateUser(ctx, store.DB, "bob", "unused-hash", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	library, err := sqlite.CreateLibrary(ctx, store.DB, "Movies", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := store.DB.Exec("INSERT INTO media_items(id,library_id,kind,title,sort_title,metadata_source,created_at,updated_at) VALUES('movie',?,'movie','Movie','Movie','filename',?,?)", library.ID, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec("INSERT INTO user_library_grants(user_id,library_id) VALUES(?,?)", bob.ID, library.ID); err != nil {
		t.Fatal(err)
	}
	service := app.ProgressService{DB: store.DB}
	fresh, err := service.Get(ctx, bob, "movie")
	if err != nil || fresh.PositionMs != 0 || fresh.Completed || fresh.UpdatedAt != nil {
		t.Fatalf("fresh=%+v err=%v", fresh, err)
	}
	saved, err := service.Save(ctx, alice, "movie", app.ProgressUpdate{PositionMs: 3000, DurationMs: 10000})
	if err != nil || saved.Completed || saved.UpdatedAt == nil {
		t.Fatalf("save=%+v err=%v", saved, err)
	}
	if _, err := service.Save(ctx, bob, "movie", app.ProgressUpdate{PositionMs: 7000, DurationMs: 10000}); err != nil {
		t.Fatal(err)
	}
	complete, err := service.Save(ctx, alice, "movie", app.ProgressUpdate{PositionMs: 10000, DurationMs: 10000})
	if err != nil || !complete.Completed {
		t.Fatalf("complete=%+v err=%v", complete, err)
	}
	replay, err := service.Save(ctx, alice, "movie", app.ProgressUpdate{PositionMs: 1000, DurationMs: 10000})
	if err != nil || replay.Completed {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
	for _, update := range []app.ProgressUpdate{{PositionMs: -1}, {DurationMs: -1}, {PositionMs: 11, DurationMs: 10}} {
		if _, err := service.Save(ctx, alice, "movie", update); !errors.Is(err, app.ErrInvalidProgress) {
			t.Fatalf("invalid %+v err=%v", update, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	service = app.ProgressService{DB: store.DB}
	for _, tc := range []struct {
		user     sqlite.User
		position int64
	}{{alice, 1000}, {bob, 7000}} {
		value, err := service.Get(ctx, tc.user, "movie")
		if err != nil || value.PositionMs != tc.position || value.DurationMs != 10000 {
			t.Fatalf("after restart=%+v err=%v", value, err)
		}
	}
	if _, err := store.DB.Exec("DELETE FROM user_library_grants"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(ctx, bob, "movie"); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatalf("revoked get=%v", err)
	}
	if _, err := service.Save(ctx, bob, "movie", app.ProgressUpdate{}); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatalf("revoked save=%v", err)
	}
	if _, err := store.DB.Exec("UPDATE users SET enabled=0 WHERE id=?", alice.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(ctx, alice, "movie"); !errors.Is(err, app.ErrUnauthorized) {
		t.Fatalf("disabled stale user=%v", err)
	}
	if _, err := service.Save(ctx, alice, "movie", app.ProgressUpdate{}); !errors.Is(err, app.ErrUnauthorized) {
		t.Fatalf("disabled stale user save=%v", err)
	}
}
