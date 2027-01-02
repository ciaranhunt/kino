package app

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"kino/internal/autosync"
	"kino/internal/store/sqlite"
	"kino/migrations"
)

func TestRefreshQueueSharedLibraryRevocation(t *testing.T) {
	ctx := t.Context()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db := store.DB
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(sqlite.Migrate(ctx, db, migrations.FS))
	library, err := sqlite.CreateLibrary(ctx, db, "Movies", "movies", t.TempDir())
	check(err)
	grants := []sqlite.RefreshLibrary{{ID: library.ID, Path: "/movie"}}
	first, _, err := sqlite.CreateRefreshKey(ctx, db, "first", grants)
	check(err)
	second, _, err := sqlite.CreateRefreshKey(ctx, db, "second", grants)
	check(err)
	ids := []string{library.ID}
	check(QueueRefreshForKey(ctx, db, first.ID, ids))
	manual, err := sqlite.StartScan(ctx, db, library.ID)
	check(err)
	deadline := time.Now().Add(time.Minute).UnixMilli()
	if _, _, err := sqlite.ClaimRefreshScan(ctx, db, deadline); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatal("manual scan conflict", err)
	}
	check(sqlite.MarkScanRunning(ctx, db, manual.ID))
	check(sqlite.MarkScanCompleted(ctx, db, manual.ID, 0, 0, 0, 0))
	scan, _, err := sqlite.ClaimRefreshScan(ctx, db, deadline)
	check(err)
	check(sqlite.MarkScanRunning(ctx, db, scan.ID))
	check(QueueRefreshForKey(ctx, db, second.ID, ids))
	check(sqlite.DeleteRefreshKey(ctx, db, second.ID))
	if err := QueueRefreshForKey(ctx, db, second.ID, ids); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("revoked key queued work", err)
	}
	_, err = sqlite.PublishRefreshScan(ctx, db, library.ID, scan.ID, nil)
	check(err)
	if _, _, err := sqlite.ClaimRefreshScan(ctx, db, deadline); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatal("revoked follow-up was retained", err)
	}
	check(QueueRefreshForKey(ctx, db, first.ID, ids))
	scan, _, err = sqlite.ClaimRefreshScan(ctx, db, deadline)
	check(err)
	check(sqlite.MarkScanRunning(ctx, db, scan.ID))
	check(sqlite.DeleteRefreshKey(ctx, db, first.ID))
	if _, err := sqlite.PublishRefreshScan(ctx, db, library.ID, scan.ID, nil); !errors.Is(err, sqlite.ErrScanTransition) {
		t.Fatal("published after revocation", err)
	}
}

func TestRefreshQueueRecoveryAndPlayback(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	path := filepath.Join(t.TempDir(), "kino.sqlite")
	open := func() *sqlite.Store {
		t.Helper()
		store, err := sqlite.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		if err := sqlite.Migrate(ctx, store.DB, migrations.FS); err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := open()
	service := ScanService{DB: store.DB}
	library, err := sqlite.CreateLibrary(ctx, store.DB, "Movies", "movies", root)
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := sqlite.CreateRefreshKey(ctx, store.DB, "MP", []sqlite.RefreshLibrary{{ID: library.ID, Path: "/movies"}})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{library.ID}
	queue := func() {
		t.Helper()
		if err := QueueRefreshForKey(ctx, store.DB, key.ID, ids); err != nil {
			t.Fatal(err)
		}
	}
	due := func() int64 {
		t.Helper()
		var at int64
		if err := store.DB.QueryRow(`SELECT due_at FROM refresh_queue WHERE library_id=?`, library.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	makeDue := func() {
		t.Helper()
		if _, err := store.DB.Exec(`UPDATE refresh_queue SET due_at=0`); err != nil {
			t.Fatal(err)
		}
	}
	before := time.Now().Add(10 * time.Second).UnixMilli()
	queue()
	first := due()
	if first < before || first > time.Now().Add(10*time.Second).UnixMilli() {
		t.Fatal("expected a fixed ten-second window", first)
	}
	var callers sync.WaitGroup
	for range 12 {
		callers.Go(func() {
			if err := QueueRefreshForKey(ctx, store.DB, key.ID, ids); err != nil {
				t.Error(err)
			}
		})
	}
	callers.Wait()
	if due() != first {
		t.Fatal("duplicate notices moved the deadline")
	}
	if _, _, err := sqlite.ClaimRefreshScan(ctx, store.DB, first-1); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatal(err)
	}
	scan, claimed, err := sqlite.ClaimRefreshScan(ctx, store.DB, first)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.MarkScanRunning(ctx, store.DB, scan.ID); err != nil {
		t.Fatal(err)
	}
	queue()
	makeDue()
	if _, _, err := sqlite.ClaimRefreshScan(ctx, store.DB, time.Now().UnixMilli()); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatal("concurrent scan", err)
	}
	if _, err := sqlite.ReplaceCatalogAndCompleteScan(ctx, store.DB, claimed.ID, scan.ID, nil); err != nil {
		t.Fatal(err)
	}
	if due() != 0 {
		t.Fatal("lost notice during scan")
	}
	interrupted, _, err := sqlite.ClaimRefreshScan(ctx, store.DB, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.MarkScanRunning(ctx, store.DB, interrupted.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = open()
	service.DB = store.DB
	if count, err := sqlite.RecoverInterruptedScans(ctx, store.DB); count != 1 || err != nil {
		t.Fatal(count, err)
	}
	movie := filepath.Join(root, "Arrival (2016).mp4")
	if err := os.WriteFile(movie, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	syncDir := t.TempDir()
	t.Setenv("KINO_SYNC_DIR", syncDir)
	if err := service.runDueRefreshes(ctx); err != nil {
		t.Fatal(err)
	}
	var itemID string
	if err := store.DB.QueryRow(`SELECT id FROM media_items WHERE library_id=?`, library.ID).Scan(&itemID); err != nil {
		t.Fatal(err)
	}
	checkPlayback := func() {
		t.Helper()
		file, err := sqlite.GetPlaybackFile(ctx, store.DB, itemID)
		if err != nil || file.RelativePath != filepath.Base(movie) {
			t.Fatal(file, err)
		}
	}
	checkPlayback()
	if status, err := autosync.Read(syncDir); err != nil || status.State != "queued" {
		t.Fatal(status, err)
	}
	checkMaintenance := func(want int) {
		t.Helper()
		if err := queueAuthorizedLibraries(ctx, store.DB); err != nil {
			t.Fatal(err)
		}
		var pending int
		if err := store.DB.QueryRow(`SELECT count(*) FROM refresh_queue`).Scan(&pending); err != nil || pending != want {
			t.Fatal(pending, err)
		}
	}
	checkMaintenance(0)
	if _, err := store.DB.Exec(`UPDATE scans SET finished_at=datetime('now','-25 hours') WHERE status='completed'`); err != nil {
		t.Fatal(err)
	}
	checkMaintenance(1)
	if err := os.Remove(movie); err != nil {
		t.Fatal(err)
	}
	queue()
	makeDue()
	if err := service.runDueRefreshes(ctx); err != nil {
		t.Fatal(err)
	}
	checkPlayback()
	if due() <= time.Now().UnixMilli() {
		t.Fatal("failed scan did not back off")
	}
	if err := os.WriteFile(movie, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	makeDue()
	if err := service.runDueRefreshes(ctx); err != nil {
		t.Fatal(err)
	}
	checkPlayback()
	scans, err := service.List(ctx, library.ID, 10)
	if err != nil || len(scans) != 5 || scans[0].Status != "completed" || scans[1].Status != "failed" {
		t.Fatal(scans, err)
	}
}
