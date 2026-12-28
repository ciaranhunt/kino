package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineMoviePilotOverview(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("KINO_POSTER_CACHE", cache)
	const id = "k_abcdefghijklmnopqrstuvwxyz"
	year := 2023
	path := filepath.Join(cache, id+".json")
	if err := os.WriteFile(path, []byte(`{"title":"三体","kind":"series","year":2023,"source":"MoviePilot","overview":"离线简介"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if CachedOverview("series", id, "三体", &year) != "离线简介" {
		t.Fatal("missing offline overview")
	}
	year++
	if CachedOverview("series", id, "三体", &year) != "" {
		t.Fatal("stale record")
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	year--
	if CachedOverview("series", id, "三体", &year) != "" {
		t.Fatal("corrupt cache")
	}
}
