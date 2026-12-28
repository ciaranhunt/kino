package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestScanFindsMoviesAndEpisodesAndSkipsSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Show", "Season 01"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"The.Matrix.1999.mkv", filepath.Join("Show", "Season 01", "Show.S01E01.mp4"), "notes.txt"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("media"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "Hidden.mkv")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "Escape.mkv")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	movies, err := Scan(context.Background(), root, "movies")
	if err != nil {
		t.Fatal(err)
	}
	if len(movies) != 1 || movies[0].Title != "The Matrix" {
		t.Fatalf("movies = %#v", movies)
	}
	episodes, err := Scan(context.Background(), root, "series")
	if err != nil {
		t.Fatal(err)
	}
	if len(episodes) != 1 || episodes[0].EpisodeNumber != 1 {
		t.Fatalf("episodes = %#v", episodes)
	}
}

func TestScanUsesDirectoryFallbackConservatively(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{
		"The Matrix (1999)/movie.mkv",
		"Severance/Season 01/S01E02.mp4",
		"S01E03.mkv",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("media"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	movies, err := Scan(context.Background(), root, "movies")
	if err != nil {
		t.Fatal(err)
	}
	if len(movies) != 1 || movies[0].Title != "The Matrix" || movies[0].Year != 1999 {
		t.Fatalf("movies = %#v", movies)
	}
	episodes, err := Scan(context.Background(), root, "series")
	if err != nil {
		t.Fatal(err)
	}
	if len(episodes) != 1 || episodes[0].SeriesTitle != "Severance" || episodes[0].EpisodeNumber != 2 {
		t.Fatalf("episodes = %#v", episodes)
	}
}

func TestScanAssignsParentArtworkWithoutLeakingLibraryRootPoster(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"poster.png":                     "library",
		"Show/poster.png":                "series",
		"Show/Season 01/folder.jpg":      "season",
		"Show/Season 01/Show.S01E01.mp4": "episode",
		"Flat.S01E01.mp4":                "flat episode",
	}
	for name, contents := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	episodes, err := Scan(context.Background(), root, "series")
	if err != nil {
		t.Fatal(err)
	}
	if len(episodes) != 2 {
		t.Fatalf("episodes = %#v", episodes)
	}
	bySeries := make(map[string]Discovered, len(episodes))
	for _, episode := range episodes {
		bySeries[episode.SeriesTitle] = episode
	}
	show := bySeries["Show"]
	if show.ArtworkPath != "Show/Season 01/folder.jpg" || show.SeasonArtworkPath != "Show/Season 01/folder.jpg" || show.SeriesArtworkPath != "Show/poster.png" {
		t.Fatalf("Show artwork = %#v", show)
	}
	flat := bySeries["Flat"]
	if flat.ArtworkPath != "poster.png" || flat.SeriesArtworkPath != "" || flat.SeasonArtworkPath != "" {
		t.Fatalf("Flat artwork inherited library root poster: %#v", flat)
	}
}

func TestScanCancellationAndMissingRoot(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, t.TempDir(), "movies"); err == nil {
		t.Fatal("expected cancellation")
	}
	if _, err := Scan(context.Background(), filepath.Join(t.TempDir(), "missing"), "movies"); err == nil {
		t.Fatal("expected missing root error")
	}
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "Movie.2024.mp4"), []byte("media"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "movies")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := Scan(context.Background(), link, "movies"); err == nil {
		t.Fatal("accepted a symlink media root that could clear the catalog")
	}
}

func TestIsWithinRoot(t *testing.T) {
	root := filepath.Join("/srv", "media")
	if !IsWithinRoot(root, filepath.Join(root, "movie.mkv")) {
		t.Fatal("expected child path to be within root")
	}
	if IsWithinRoot(root, filepath.Join(root, "..", "private", "secret.mkv")) {
		t.Fatal("accepted traversal path")
	}
}

func TestScanParentSidecarsAndLongEpisodes(t *testing.T) {
	root := t.TempDir()
	for name, data := range map[string]string{
		"tvshow.nfo":                 "<tvshow><title>Library</title></tvshow>",
		"Demo/tvshow.nfo":            "<tvshow><title> Local </title><plot>Series</plot><year>2020</year></tvshow>",
		"Demo/Season 01/season.nfo":  "<season><title>First</title><plot>Season</plot><year>2021</year></season>",
		"Demo/Season 01/S01E123.TS":  "video",
		"Demo/Season 01/S01E123.nfo": "<episodedetails><title>Episode</title></episodedetails>",
		"Flat.S01E100.mp4":           "video",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	items, err := Scan(context.Background(), root, "series")
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	got := items[0]
	if got.Title != "Episode" || got.EpisodeNumber != 123 || got.ContentType != "video/mp2t" ||
		got.Series != (ParentMetadata{"Local", "Series", 2020}) || got.Season != (ParentMetadata{"First", "Season", 2021}) {
		t.Fatalf("episode=%+v", got)
	}
	if items[1].EpisodeNumber != 100 || items[1].Series.Title != "" {
		t.Fatalf("flat=%+v", items[1])
	}
	if _, ok := ParseVideo("Demo.S01E1234.mkv", "series"); ok {
		t.Fatal("truncated four-digit episode")
	}
}

func TestLabelPartsOnlyMatchesCompletePairs(t *testing.T) {
	items := []Discovered{
		{RelativePath: "one/Title-PartB - 1080p.mp4", Title: "Local"},
		{RelativePath: "one/Title-PartA - 1080p.mp4", Title: "Local"},
		{RelativePath: "two/Title-PartB - 1080p.mp4", Title: "Local"},
		{RelativePath: "two/Title-PartA - 720p.mp4", Title: "Local"},
		{RelativePath: "two/Title-Party.mp4", Title: "Local"},
	}
	labelParts(items)
	for i, want := range []string{"Local · 分段 B", "Local · 分段 A", "Local", "Local", "Local"} {
		if items[i].Title != want {
			t.Fatalf("item %d title=%q", i, items[i].Title)
		}
	}
}
