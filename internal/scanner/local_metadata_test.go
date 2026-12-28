package scanner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyLocalMetadata(t *testing.T) {
	dir := t.TempDir()
	media := filepath.Join(dir, "Movie.2020.mkv")
	if err := os.WriteFile(media, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Movie.2020.nfo"), []byte("<movie><title>Local Title</title><plot>A plot</plot><year>2021</year></movie>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "poster.jpg"), []byte("jpg"), 0600); err != nil {
		t.Fatal(err)
	}
	item := Discovered{Title: "Filename", Kind: "movie"}
	if err := ApplyLocalMetadata(&item, media); err != nil {
		t.Fatal(err)
	}
	if item.Title != "Local Title" || item.Year != 2021 || item.Overview != "A plot" || item.ArtworkPath == "" {
		t.Fatalf("metadata=%#v", item)
	}
}

func TestApplyLocalMetadataIgnoresSymlinkSidecars(t *testing.T) {
	dir := t.TempDir()
	media := filepath.Join(dir, "Movie.2020.mkv")
	outside := t.TempDir()
	if err := os.WriteFile(media, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "Movie.2020.nfo"), []byte("<movie><title>Secret</title></movie>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "poster.jpg"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "Movie.2020.nfo"), filepath.Join(dir, "Movie.2020.nfo")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "poster.jpg"), filepath.Join(dir, "poster.jpg")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	item := Discovered{Title: "Filename", Kind: "movie"}
	if err := ApplyLocalMetadata(&item, media); err != nil {
		t.Fatal(err)
	}
	if item.Title != "Filename" || item.ArtworkPath != "" {
		t.Fatalf("symlink sidecars were used: %#v", item)
	}
}

func TestApplyLocalMetadataBoundsNFOAndStillFindsArtwork(t *testing.T) {
	dir := t.TempDir()
	media := filepath.Join(dir, "Movie.2020.mkv")
	if err := os.WriteFile(media, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	oversized := make([]byte, maxNFOFileBytes+1)
	for index := range oversized {
		oversized[index] = 'x'
	}
	if err := os.WriteFile(strings.TrimSuffix(media, filepath.Ext(media))+".nfo", oversized, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "poster.jpg"), []byte("jpg"), 0600); err != nil {
		t.Fatal(err)
	}
	item := Discovered{Title: "Filename", Kind: "movie"}
	if err := ApplyLocalMetadata(&item, media); !errors.Is(err, errNFOTooLarge) {
		t.Fatalf("error = %v, want oversized NFO error", err)
	}
	if item.Title != "Filename" || item.ArtworkPath == "" {
		t.Fatalf("metadata = %#v", item)
	}
}

func TestParentCacheRejectsInvalidSidecars(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "tvshow.nfo")
	if err := os.WriteFile(outside, []byte("<tvshow><title>Outside</title></tvshow>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "tvshow.nfo")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got := (parentCache{}).read(dir, "tvshow"); got != (ParentMetadata{}) {
		t.Fatalf("followed symlink: %+v", got)
	}
	for _, data := range []string{"<movie><title>Wrong</title></movie>", "<season>", "<season><title>Large</title>" + strings.Repeat(" ", maxNFOFileBytes) + "</season>"} {
		if err := os.WriteFile(filepath.Join(dir, "season.nfo"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if got := (parentCache{}).read(dir, "season"); got != (ParentMetadata{}) {
			t.Fatalf("invalid metadata: %+v", got)
		}
	}
}
