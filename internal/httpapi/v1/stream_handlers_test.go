package v1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"kino/internal/store/sqlite"
)

func streamFixture(t *testing.T) (*catalogTestServer, string, string) {
	t.Helper()
	s := newCatalogTestServer(t)
	library, err := sqlite.GetLibrary(context.Background(), s.store.DB, s.libraryID)
	if err != nil {
		t.Fatal(err)
	}
	var id, relative string
	err = s.store.DB.QueryRow("SELECT i.id,f.relative_path FROM media_items i JOIN media_files f ON f.media_item_id=i.id WHERE i.kind='movie' ORDER BY i.id LIMIT 1").Scan(&id, &relative)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(library.RootPath, relative), []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	return s, id, library.RootPath
}

func streamRequest(h http.Handler, method, path, byteRange string, session *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	if session != nil {
		r.AddCookie(session)
	}
	if byteRange != "" {
		r.Header.Set("Range", byteRange)
	}
	for key, value := range headers {
		r.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestStreamFullHeadAndSingleRanges(t *testing.T) {
	s, id, _ := streamFixture(t)
	path := "/api/v1/items/" + id + "/stream"
	tests := []struct {
		name, method, byteRange    string
		status                     int
		body, contentRange, length string
	}{
		{"full", "GET", "", 200, "0123456789", "", "10"},
		{"head", "HEAD", "", 200, "", "", "10"},
		{"head ignores range", "HEAD", "bytes=2-4", 200, "", "", "10"},
		{"start", "GET", "bytes=0-2", 206, "012", "bytes 0-2/10", "3"},
		{"middle", "GET", "bytes=3-6", 206, "3456", "bytes 3-6/10", "4"},
		{"suffix", "GET", "bytes=-3", 206, "789", "bytes 7-9/10", "3"},
		{"open end", "GET", "bytes=7-", 206, "789", "bytes 7-9/10", "3"},
		{"clipped end", "GET", "bytes=8-99", 206, "89", "bytes 8-9/10", "2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := streamRequest(s.handler, tc.method, path, tc.byteRange, s.admin, nil)
			if w.Code != tc.status || w.Body.String() != tc.body || w.Header().Get("Content-Range") != tc.contentRange || w.Header().Get("Content-Length") != tc.length {
				t.Fatalf("status=%d headers=%v body=%q", w.Code, w.Header(), w.Body.String())
			}
			if w.Header().Get("Accept-Ranges") != "bytes" || w.Header().Get("ETag") == "" || w.Header().Get("Last-Modified") == "" || w.Header().Get("Content-Type") != "video/x-matroska" {
				t.Fatalf("headers=%v", w.Header())
			}
		})
	}
	for _, value := range []string{"bytes=10-", "bytes=4-2", "bytes=-0", "bytes=nope", "bytes=0-1,5-6", "items=1-2"} {
		w := streamRequest(s.handler, "GET", path, value, s.admin, nil)
		if w.Code != 416 || w.Header().Get("Content-Range") != "bytes */10" {
			t.Fatalf("range %q: %d %v", value, w.Code, w.Header())
		}
	}
	etag := streamRequest(s.handler, "GET", path, "", s.admin, nil).Header().Get("ETag")
	if w := streamRequest(s.handler, "GET", path, "", s.admin, map[string]string{"If-None-Match": etag}); w.Code != 304 || w.Body.Len() != 0 {
		t.Fatalf("conditional=%d body=%q", w.Code, w.Body.String())
	}
	if w := streamRequest(s.handler, "GET", path, "bytes=0-1", s.admin, map[string]string{"If-Range": etag}); w.Code != 206 {
		t.Fatalf("If-Range match=%d", w.Code)
	}
	if w := streamRequest(s.handler, "GET", path, "bytes=0-1", s.admin, map[string]string{"If-Range": strconv.Quote("outdated")}); w.Code != 200 || w.Body.String() != "0123456789" {
		t.Fatalf("If-Range miss=%d", w.Code)
	}
}

func TestStreamChecksAccessBeforeRangeAndCache(t *testing.T) {
	s, id, root := streamFixture(t)
	path := "/api/v1/items/" + id + "/stream"
	etag := streamRequest(s.handler, "GET", path, "", s.admin, nil).Header().Get("ETag")
	if w := streamRequest(s.handler, "GET", path, "bytes=0-1", nil, nil); w.Code != 401 {
		t.Fatalf("anonymous=%d", w.Code)
	}
	denied := s.viewer(t, "stream-denied", false)
	granted := s.viewer(t, "stream-granted", true)
	if w := streamRequest(s.handler, "GET", path, "bytes=0-1", granted, nil); w.Code != 206 {
		t.Fatalf("granted=%d", w.Code)
	}
	for _, method := range []string{"GET", "HEAD"} {
		w := streamRequest(s.handler, method, path, "bytes=999-", denied, map[string]string{"If-None-Match": etag})
		if w.Code != 404 || w.Header().Get("Content-Range") != "" || w.Header().Get("ETag") != "" || strings.Contains(w.Body.String(), root) {
			t.Fatalf("denied=%d headers=%v body=%q", w.Code, w.Header(), w.Body.String())
		}
	}
	if _, err := s.store.DB.Exec("DELETE FROM user_library_grants"); err != nil {
		t.Fatal(err)
	}
	if w := streamRequest(s.handler, "GET", path, "", granted, map[string]string{"If-None-Match": etag}); w.Code != 404 {
		t.Fatalf("revoked=%d", w.Code)
	}
	if _, err := s.store.DB.Exec("UPDATE users SET enabled=0 WHERE name='stream-granted'"); err != nil {
		t.Fatal(err)
	}
	if w := streamRequest(s.handler, "GET", path, "", granted, nil); w.Code != 401 {
		t.Fatalf("disabled=%d", w.Code)
	}
	if w := streamRequest(s.handler, "GET", "/api/v1/items/missing/stream", "", s.admin, nil); w.Code != 404 {
		t.Fatalf("missing=%d", w.Code)
	}
	var seriesID string
	if err := s.store.DB.QueryRow("SELECT id FROM media_items WHERE kind='series' LIMIT 1").Scan(&seriesID); err != nil {
		t.Fatal(err)
	}
	if w := streamRequest(s.handler, "GET", "/api/v1/items/"+seriesID+"/stream", "", s.admin, nil); w.Code != 404 {
		t.Fatalf("series=%d", w.Code)
	}
}

func TestStreamRejectsUnsafeAndMissingFiles(t *testing.T) {
	s, id, root := streamFixture(t)
	outside := filepath.Join(t.TempDir(), "outside.mp4")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape.mp4")); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{"../outside.mp4", outside, "escape.mp4", "missing.mp4", "."} {
		if _, err := s.store.DB.Exec("UPDATE media_files SET relative_path=? WHERE media_item_id=?", relative, id); err != nil {
			t.Fatal(err)
		}
		w := streamRequest(s.handler, "GET", "/api/v1/items/"+id+"/stream", "", s.admin, nil)
		if w.Code != 404 || strings.Contains(w.Body.String(), root) || strings.Contains(w.Body.String(), "private") {
			t.Fatalf("unsafe %q: %d %s", relative, w.Code, w.Body.String())
		}
	}
}
