package v1

import (
	"context"
	"encoding/json"
	"kino/internal/scanner"
	"kino/internal/store/sqlite"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLibraryManagementRequiresAdminAndCSRF(t *testing.T) {
	_, handler := newUS1Server(t)
	unauthorized := doJSON(t, handler, http.MethodPost, "/api/v1/libraries", "{}")
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", unauthorized.Code)
	}
	setup := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	if setup.Code != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setup.Code, setup.Body.String())
	}
	var session, csrf *http.Cookie
	for _, cookie := range setup.Result().Cookies() {
		if cookie.Name == "kino_session" {
			session = cookie
		}
		if cookie.Name == "kino_csrf" {
			csrf = cookie
		}
	}
	if session == nil || csrf == nil {
		t.Fatal("missing session or CSRF cookie")
	}
	root := t.TempDir()
	body := "{\"name\":\"Movies\",\"type\":\"movies\",\"rootPath\":\"" + root + "\"}"
	missingRequest := httptest.NewRequest(http.MethodPost, "/api/v1/libraries", strings.NewReader(body))
	missingRequest.Header.Set("Content-Type", "application/json")
	missingRequest.AddCookie(session)
	missingResponse := httptest.NewRecorder()
	handler.ServeHTTP(missingResponse, missingRequest)
	withoutCSRF := missingResponse
	if withoutCSRF.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status=%d", withoutCSRF.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/libraries", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf.Value)
	req.AddCookie(session)
	req.AddCookie(csrf)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusCreated {
		t.Fatalf("create library status=%d body=%s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), root) == false {
		t.Fatalf("administrator did not receive root path: %s", res.Body.String())
	}
}

func TestLibraryCannotUseFileAsRoot(t *testing.T) {
	_, handler := newUS1Server(t)
	setup := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	var session, csrf *http.Cookie
	for _, c := range setup.Result().Cookies() {
		if c.Name == "kino_session" {
			session = c
		}
		if c.Name == "kino_csrf" {
			csrf = c
		}
	}
	file := t.TempDir() + "/file"
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	body := "{\"name\":\"Bad\",\"type\":\"movies\",\"rootPath\":\"" + file + "\"}"
	req := httptest.NewRequest(http.MethodPost, "/api/v1/libraries", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf.Value)
	req.AddCookie(session)
	req.AddCookie(csrf)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
}

func TestLibraryIndexPathsAreAdminOnlyAndRemovalKeepsMedia(t *testing.T) {
	store, handler := newUS1Server(t)
	root := t.TempDir()
	media := root + "/Keep.Movie.2024.mp4"
	if err := os.WriteFile(media, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	setup := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	var session *http.Cookie
	for _, cookie := range setup.Result().Cookies() {
		if cookie.Name == "kino_session" {
			session = cookie
		}
	}
	body := "{\"name\":\"Movies\",\"type\":\"movies\",\"rootPath\":\"" + root + "\"}"
	created := doJSON(t, handler, http.MethodPost, "/api/v1/libraries", body, session)
	if created.Code != http.StatusCreated {
		t.Fatalf("create=%d %s", created.Code, created.Body.String())
	}
	var library struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &library); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.ReplaceCatalog(context.Background(), store.DB, library.ID, "test-scan", []scanner.Discovered{{Kind: "movie", Title: "Keep Movie", RelativePath: "Keep.Movie.2024.mp4", ContentType: "video/mp4", ModifiedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	adminIndex := doJSON(t, handler, http.MethodGet, "/api/v1/libraries/"+library.ID+"/admin-catalog", "", session)
	if adminIndex.Code != http.StatusOK || !strings.Contains(adminIndex.Body.String(), "relativePaths") {
		t.Fatalf("admin index=%d %s", adminIndex.Code, adminIndex.Body.String())
	}
	anonymous := httptest.NewRecorder()
	handler.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/api/v1/libraries/unknown/items", nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous index=%d", anonymous.Code)
	}
	removed := doJSON(t, handler, http.MethodDelete, "/api/v1/libraries/"+library.ID, "", session)
	if removed.Code != http.StatusNoContent {
		t.Fatalf("remove=%d %s", removed.Code, removed.Body.String())
	}
	if _, err := os.Stat(media); err != nil {
		t.Fatalf("library removal deleted media: %v", err)
	}
}
