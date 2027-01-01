package v1

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kino/internal/store/sqlite"
)

func TestRefreshKeyManagement(t *testing.T) {
	s := newCatalogTestServer(t)
	ctx := t.Context()
	db := s.store.DB
	movies, err := sqlite.CreateLibrary(ctx, db, "Movies", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "/api/v1/refresh-keys"
	body := fmt.Sprintf(`{"name":"MoviePilot","libraries":[{"id":%q,"path":"/media/tvshow"},{"id":%q,"path":"/media/movie"}]}`, s.libraryID, movies.ID)
	viewer := s.viewer(t, "viewer", true)
	if res := getJSON(t, s.handler, endpoint, nil); res.Code != http.StatusUnauthorized {
		t.Fatal(res.Code)
	}
	for _, method := range []string{"GET", "POST", "DELETE"} {
		path := endpoint
		if method == "DELETE" {
			path += "/missing"
		}
		if res := doJSON(t, s.handler, method, path, body, viewer); res.Code != http.StatusForbidden {
			t.Fatalf("viewer %s: %d", method, res.Code)
		}
		if method != "GET" {
			req := httptest.NewRequest(method, path, strings.NewReader(body))
			req.AddCookie(s.admin)
			res := httptest.NewRecorder()
			s.handler.ServeHTTP(res, req)
			if res.Code != http.StatusForbidden {
				t.Fatalf("missing CSRF %s: %d", method, res.Code)
			}
		}
	}
	for _, invalid := range []string{
		`{"name":"test","libraries":[]}`,
		strings.Replace(body, "/media/tvshow", "relative", 1),
		strings.Replace(body, movies.ID, "missing", 1),
		strings.Replace(body, movies.ID, s.libraryID, 1),
		strings.Replace(body, "/media/movie", "/media/tvshow/", 1),
	} {
		if res := doJSON(t, s.handler, "POST", endpoint, invalid, s.admin); res.Code != http.StatusBadRequest {
			t.Fatalf("invalid mapping: %d", res.Code)
		}
	}
	res := doJSON(t, s.handler, "POST", endpoint, body, s.admin)
	var issued struct {
		sqlite.RefreshKey
		Token string `json:"token"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &issued); err != nil || res.Code != http.StatusCreated || issued.Token == "" || len(issued.Libraries) != 2 {
		t.Fatalf("issue: %d %v", res.Code, err)
	}
	var stored []byte
	digest := sha256.Sum256([]byte(issued.Token))
	if err := db.QueryRow(`SELECT token_hash FROM refresh_keys WHERE id=?`, issued.ID).Scan(&stored); err != nil || !bytes.Equal(stored, digest[:]) {
		t.Fatal("expected only the token digest", err)
	}
	list := getJSON(t, s.handler, endpoint, s.admin)
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), "token") || !strings.Contains(list.Body.String(), issued.ID) || strings.Count(list.Body.String(), "createdAt") != 1 {
		t.Fatal("unexpected key list")
	}
	if err := sqlite.DeleteLibrary(ctx, db, movies.ID); err != nil {
		t.Fatal(err)
	}
	key, err := sqlite.LookupRefreshKey(ctx, db, issued.Token)
	if err != nil || len(key.Libraries) != 1 || key.Libraries[0].ID != s.libraryID {
		t.Fatal(key, err)
	}
	if res := doJSON(t, s.handler, "DELETE", endpoint+"/"+issued.ID, "", s.admin); res.Code != http.StatusNoContent {
		t.Fatal(res.Code)
	}
	if _, err := sqlite.LookupRefreshKey(ctx, db, issued.Token); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatal(err)
	}
}
