package sqlite

import (
	"context"
	"errors"
	"kino/internal/scanner"
	"kino/migrations"
	"testing"
	"time"
)

func TestReplaceCatalogIsIdempotentAndRemovesDeletedMedia(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	lib, err := CreateLibrary(context.Background(), store.DB, "Shows", "series", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	items := []scanner.Discovered{
		{RelativePath: "Show.S01E01.mkv", Kind: "episode", Title: "Show S01E01", SeriesTitle: "Show", SeasonNumber: 1, EpisodeNumber: 1, SeriesArtworkPath: "Show/poster.png", SeasonArtworkPath: "Show/Season 01/folder.jpg", SizeBytes: 12, ModifiedAt: time.Now(), ContentType: "video/x-matroska", ETag: "a"},
		{RelativePath: "Show.S01E02.mkv", Kind: "episode", Title: "Show S01E02", SeriesTitle: "Show", SeasonNumber: 1, EpisodeNumber: 2, SeriesArtworkPath: "Show/poster.png", SeasonArtworkPath: "Show/Season 01/folder.jpg", SizeBytes: 13, ModifiedAt: time.Now(), ContentType: "video/x-matroska", ETag: "b"},
	}
	first, err := ReplaceCatalog(context.Background(), store.DB, lib.ID, "scan-1", items)
	if err != nil {
		t.Fatal(err)
	}
	if first.ItemsCreated != 2 {
		t.Fatalf("first stats=%#v", first)
	}
	var parentCount int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM media_items WHERE library_id=? AND kind IN ('series','season')", lib.ID).Scan(&parentCount); err != nil || parentCount != 2 {
		t.Fatalf("parent count=%d err=%v", parentCount, err)
	}
	for kind, want := range map[string]string{"series": "Show/poster.png", "season": "Show/Season 01/folder.jpg"} {
		var artwork string
		if err := store.DB.QueryRow("SELECT artwork_path FROM media_items WHERE library_id=? AND kind=?", lib.ID, kind).Scan(&artwork); err != nil || artwork != want {
			t.Fatalf("%s artwork=%q err=%v", kind, artwork, err)
		}
	}
	var before string
	if err := store.DB.QueryRow("SELECT id FROM media_items WHERE library_id=? AND kind='series'", lib.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	second, err := ReplaceCatalog(context.Background(), store.DB, lib.ID, "scan-2", items)
	if err != nil {
		t.Fatal(err)
	}
	if second.ItemsUpdated != 2 {
		t.Fatalf("second stats=%#v", second)
	}
	var after string
	if err := store.DB.QueryRow("SELECT id FROM media_items WHERE library_id=? AND kind='series'", lib.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("series ID changed after rescan: %s -> %s", before, after)
	}
	third, err := ReplaceCatalog(context.Background(), store.DB, lib.ID, "scan-3", items[:1])
	if err != nil {
		t.Fatal(err)
	}
	if third.ItemsRemoved != 1 {
		t.Fatalf("third stats=%#v", third)
	}
	var files int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM media_files WHERE media_item_id IN (SELECT id FROM media_items WHERE library_id=?)", lib.ID).Scan(&files); err != nil || files != 1 {
		t.Fatalf("file count=%d err=%v", files, err)
	}
}

func TestReplaceCatalogAndCompleteScanCommitsAtomically(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	lib, err := CreateLibrary(context.Background(), store.DB, "Movies", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scan, err := StartScan(context.Background(), store.DB, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkScanRunning(context.Background(), store.DB, scan.ID); err != nil {
		t.Fatal(err)
	}
	items := []scanner.Discovered{{
		RelativePath: "Original.Movie.2024.mp4",
		Kind:         "movie",
		Title:        "Original Movie",
		ContentType:  "video/mp4",
		ModifiedAt:   time.Now(),
	}}
	stats, err := ReplaceCatalogAndCompleteScan(context.Background(), store.DB, lib.ID, scan.ID, items)
	if err != nil {
		t.Fatal(err)
	}
	if stats.FilesSeen != 1 || stats.ItemsCreated != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	completed, err := GetScan(context.Background(), store.DB, scan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Status != "completed" || completed.FinishedAt == nil || completed.FilesSeen != 1 || completed.ItemsCreated != 1 {
		t.Fatalf("completed scan = %+v", completed)
	}

	failed, err := StartScan(context.Background(), store.DB, lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkScanFailed(context.Background(), store.DB, failed.ID, "failed before catalog commit"); err != nil {
		t.Fatal(err)
	}
	replacement := []scanner.Discovered{{
		RelativePath: "Replacement.Movie.2025.mp4",
		Kind:         "movie",
		Title:        "Replacement Movie",
		ContentType:  "video/mp4",
		ModifiedAt:   time.Now(),
	}}
	if _, err := ReplaceCatalogAndCompleteScan(context.Background(), store.DB, lib.ID, failed.ID, replacement); !errors.Is(err, ErrScanTransition) {
		t.Fatalf("failed scan completion error = %v", err)
	}
	var count int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM media_items WHERE library_id=?", lib.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("failed completion changed catalog: item count = %d", count)
	}
	var title string
	if err := store.DB.QueryRow("SELECT title FROM media_items WHERE library_id=?", lib.ID).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "Original Movie" {
		t.Fatalf("failed completion changed title to %q", title)
	}
}

func TestParentMetadataRescan(t *testing.T) {
	ctx := context.Background()
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(ctx, store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	lib, err := CreateLibrary(ctx, store.DB, "Shows", "series", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	items := []scanner.Discovered{{Kind: "episode", RelativePath: "Demo.S01E100.ts", SeriesTitle: "Demo", Title: "Episode", Overview: "Episode plot", SeasonNumber: 1, EpisodeNumber: 100, ContentType: "video/mp2t", ModifiedAt: time.Now()}}
	if _, err := ReplaceCatalog(ctx, store.DB, lib.ID, "first", items); err != nil {
		t.Fatal(err)
	}
	items[0].Series = scanner.ParentMetadata{Title: "Local", Overview: "Series plot", Year: 2020}
	items[0].Season = scanner.ParentMetadata{Title: "First", Overview: "Season plot", Year: 2021}
	if _, err := ReplaceCatalog(ctx, store.DB, lib.ID, "second", items); err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[string]scanner.ParentMetadata{"series": items[0].Series, "season": items[0].Season} {
		var got scanner.ParentMetadata
		var count int
		if err := store.DB.QueryRow("SELECT count(*),title,overview,year FROM media_items WHERE kind=?", kind).Scan(&count, &got.Title, &got.Overview, &got.Year); err != nil || count != 1 || got != want {
			t.Fatalf("%s count=%d got=%+v err=%v", kind, count, got, err)
		}
	}
}
