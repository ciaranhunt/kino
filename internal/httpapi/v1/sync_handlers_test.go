package v1

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino/internal/store/sqlite"
)

func TestSyncAdminOnly(t *testing.T) {
	s := newCatalogTestServer(t)
	const path = "/api/v1/sync"
	t.Setenv("KINO_SYNC_DIR", "")
	viewer := s.viewer(t, "sync-viewer", true)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if got := doJSON(t, s.handler, method, path, ""); got.Code != 401 {
			t.Fatalf("anonymous %s: %d", method, got.Code)
		}
		if got := doJSON(t, s.handler, method, path, "", viewer); got.Code != 403 {
			t.Fatalf("viewer %s: %d", method, got.Code)
		}
	}
	get := func(state string, enabled bool) {
		t.Helper()
		got := getJSON(t, s.handler, path, s.admin)
		var status syncResponse
		if got.Code != 200 || got.Header().Get("Cache-Control") != "private, no-store" || json.Unmarshal(got.Body.Bytes(), &status) != nil || status.State != state || status.Enabled != enabled {
			t.Fatalf("%s: %d %s", state, got.Code, got.Body.String())
		}
	}
	post := func(want int) {
		t.Helper()
		got := doJSON(t, s.handler, http.MethodPost, path, "", s.admin)
		if got.Code != want {
			t.Fatalf("POST: %d %s", got.Code, got.Body.String())
		}
	}
	get("disabled", false)
	post(http.StatusServiceUnavailable)
	dir := t.TempDir()
	t.Setenv("KINO_SYNC_DIR", dir)
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.AddCookie(s.admin)
	res := httptest.NewRecorder()
	s.handler.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF: %d", res.Code)
	}
	get("idle", true)
	post(http.StatusAccepted)
	get("queued", true)
	post(http.StatusConflict)
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := getJSON(t, s.handler, path, s.admin); got.Code != 503 || strings.Contains(got.Body.String(), dir) {
		t.Fatalf("invalid status: %d %s", got.Code, got.Body.String())
	}
	post(http.StatusServiceUnavailable)
}

func TestPublishedCacheHotSwitch(t *testing.T) {
	dir, fallback := t.TempDir(), t.TempDir()
	t.Setenv("KINO_SYNC_DIR", dir)
	t.Setenv("KINO_POSTER_CACHE", fallback)
	s := newCatalogTestServer(t)
	id := s.artworkItem(t, "")
	if _, err := s.store.DB.Exec("UPDATE media_items SET title='Film',year=2024 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	itemURL := "/api/v1/items/" + id
	posterURL := itemURL + "/artwork"
	writeCache := func(root, overview string) {
		t.Helper()
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		poster := filepath.Join(root, id+".poster")
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		img.Set(0, 0, color.RGBA{R: overview[0], A: 255})
		var data bytes.Buffer
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(poster, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(1700000000, 0)
		if err := os.Chtimes(poster, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		metadata := `{"source":"MoviePilot","kind":"movie","title":"Film","year":2024,"match_method":"override","overview":"` + overview + `"}`
		if err := os.WriteFile(filepath.Join(root, id+".json"), []byte(metadata), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(overview string) string {
		t.Helper()
		got := getJSON(t, s.handler, itemURL, s.admin)
		var item sqlite.MediaItem
		if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &item) != nil || !item.HasArtwork || item.Overview == nil || *item.Overview != overview {
			t.Fatalf("metadata: %d %s", got.Code, got.Body.String())
		}
		libraries := getJSON(t, s.handler, "/api/v1/libraries", s.admin)
		var result struct{ ArtworkVersion string }
		if json.Unmarshal(libraries.Body.Bytes(), &result) != nil || result.ArtworkVersion == "" || bytes.Contains(libraries.Body.Bytes(), []byte(dir)) {
			t.Fatalf("version: %s", libraries.Body.String())
		}
		return result.ArtworkVersion
	}
	writeCache(fallback, "old")
	oldVersion := check("old")
	old := getJSON(t, s.handler, posterURL, s.admin)
	const version = "v-0123456789abcdef0123456789abcdef"
	writeCache(filepath.Join(dir, version), "new")
	publish := func(state string) {
		t.Helper()
		data := `{"state":"` + state + `","version":"` + version + `"}`
		if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	publish("success")
	if got := getJSON(t, s.handler, "/api/v1/sync", s.admin); !bytes.Contains(got.Body.Bytes(), []byte(`"state":"success"`)) {
		t.Fatalf("sync status: %s", got.Body.String())
	}
	newVersion := check("new")
	if newVersion == oldVersion {
		t.Fatal("browser artwork version did not change")
	}
	req := httptest.NewRequest(http.MethodGet, posterURL, nil)
	req.AddCookie(s.admin)
	req.Header.Set("If-None-Match", old.Header().Get("ETag"))
	res := httptest.NewRecorder()
	s.handler.ServeHTTP(res, req)
	if res.Code != 200 || res.Header().Get("ETag") == old.Header().Get("ETag") {
		t.Fatalf("stale poster: %d %s", res.Code, res.Header().Get("ETag"))
	}
	if old.Body.Len() != res.Body.Len() || bytes.Equal(old.Body.Bytes(), res.Body.Bytes()) {
		t.Fatal("expected different posters of the same size")
	}
	for _, state := range []string{"running", "failed"} {
		publish(state)
		if check("new") != newVersion {
			t.Fatal("lost last published version")
		}
	}
}
