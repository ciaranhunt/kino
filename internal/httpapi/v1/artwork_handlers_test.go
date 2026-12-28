package v1

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"kino/internal/store/sqlite"
)

func writePNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
func (s *catalogTestServer) artworkItem(t *testing.T, path string) string {
	t.Helper()
	var id string
	if err := s.store.DB.QueryRow("SELECT id FROM media_items WHERE library_id=? AND kind='movie' LIMIT 1", s.libraryID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.DB.Exec("UPDATE media_items SET artwork_path=? WHERE id=?", path, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestArtworkRequiresLibraryAccessAndSupportsConditionalCaching(t *testing.T) {
	s := newCatalogTestServer(t)
	library, err := sqlite.GetLibrary(context.Background(), s.store.DB, s.libraryID)
	if err != nil {
		t.Fatal(err)
	}
	writePNG(t, filepath.Join(library.RootPath, "poster.png"))
	id := s.artworkItem(t, "poster.png")
	viewer := s.viewer(t, "artwork-granted", true)
	if response := getJSON(t, s.handler, "/api/v1/items/"+id+"/artwork", nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous artwork=%d", response.Code)
	}
	for _, session := range []*http.Cookie{s.admin, viewer} {
		response := getJSON(t, s.handler, "/api/v1/items/"+id+"/artwork", session)
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/png" || response.Header().Get("ETag") == "" || response.Body.Len() == 0 {
			t.Fatalf("artwork=%d headers=%v", response.Code, response.Header())
		}
		request := httptest.NewRequest(http.MethodGet, "/api/v1/items/"+id+"/artwork", nil)
		request.AddCookie(session)
		request.Header.Set("If-None-Match", response.Header().Get("ETag"))
		conditional := httptest.NewRecorder()
		s.handler.ServeHTTP(conditional, request)
		if conditional.Code != http.StatusNotModified || conditional.Body.Len() != 0 {
			t.Fatalf("conditional=%d", conditional.Code)
		}
	}
	head := httptest.NewRequest(http.MethodHead, "/api/v1/items/"+id+"/artwork", nil)
	head.AddCookie(s.admin)
	headResponse := httptest.NewRecorder()
	s.handler.ServeHTTP(headResponse, head)
	if headResponse.Code != http.StatusOK || headResponse.Body.Len() != 0 || headResponse.Header().Get("Last-Modified") == "" {
		t.Fatalf("HEAD artwork=%d headers=%v body=%d", headResponse.Code, headResponse.Header(), headResponse.Body.Len())
	}
	unassigned := s.viewer(t, "artwork-denied", false)
	if response := getJSON(t, s.handler, "/api/v1/items/"+id+"/artwork", unassigned); response.Code != http.StatusNotFound {
		t.Fatalf("unassigned artwork=%d", response.Code)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/items/"+id+"/artwork", nil)
	request.AddCookie(viewer)
	request.Header.Set("If-None-Match", getJSON(t, s.handler, "/api/v1/items/"+id+"/artwork", s.admin).Header().Get("ETag"))
	if _, err := s.store.DB.Exec("DELETE FROM user_library_grants WHERE user_id=(SELECT id FROM users WHERE name='artwork-granted')"); err != nil {
		t.Fatal(err)
	}
	revoked := httptest.NewRecorder()
	s.handler.ServeHTTP(revoked, request)
	if revoked.Code != http.StatusNotFound {
		t.Fatalf("revoked conditional artwork=%d", revoked.Code)
	}
}

func TestImportedPosterUsesLibraryPermissions(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("KINO_POSTER_CACHE", cache)
	s := newCatalogTestServer(t)
	id := s.artworkItem(t, "")
	path := filepath.Join(cache, id+".poster")
	writePNG(t, path)
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	item, err := sqlite.GetMediaItem(context.Background(), s.store.DB, id)
	if err != nil || !item.HasArtwork {
		t.Fatalf("cached artwork missing: %v", err)
	}
	url := "/api/v1/items/" + id + "/artwork"
	if got := getJSON(t, s.handler, url, s.admin); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), want) {
		t.Fatalf("cached artwork response %d", got.Code)
	}
	if got := getJSON(t, s.handler, url, s.viewer(t, "cache-denied", false)); got.Code != 404 {
		t.Fatalf("unassigned artwork response %d", got.Code)
	}
}

func TestArtworkRejectsTraversalAndSymlinkEscape(t *testing.T) {
	s := newCatalogTestServer(t)
	library, err := sqlite.GetLibrary(context.Background(), s.store.DB, s.libraryID)
	if err != nil {
		t.Fatal(err)
	}
	id := s.artworkItem(t, "../outside.png")
	writePNG(t, filepath.Join(filepath.Dir(library.RootPath), "outside.png"))
	if response := getJSON(t, s.handler, "/api/v1/items/"+id+"/artwork", s.admin); response.Code != http.StatusNotFound {
		t.Fatalf("traversal=%d", response.Code)
	}
	outside := filepath.Join(t.TempDir(), "outside.png")
	writePNG(t, outside)
	if err := os.Symlink(outside, filepath.Join(library.RootPath, "escape.png")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := s.store.DB.Exec("UPDATE media_items SET artwork_path='escape.png' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if response := getJSON(t, s.handler, "/api/v1/items/"+id+"/artwork", s.admin); response.Code != http.StatusNotFound {
		t.Fatalf("symlink escape=%d", response.Code)
	}
}

func TestArtworkRejectsNonImageBytes(t *testing.T) {
	s := newCatalogTestServer(t)
	library, err := sqlite.GetLibrary(context.Background(), s.store.DB, s.libraryID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(library.RootPath, "bad.png"), bytes.Repeat([]byte("x"), 20), 0600); err != nil {
		t.Fatal(err)
	}
	id := s.artworkItem(t, "bad.png")
	if response := getJSON(t, s.handler, "/api/v1/items/"+id+"/artwork", s.admin); response.Code != http.StatusNotFound {
		t.Fatalf("invalid image=%d", response.Code)
	}
}
