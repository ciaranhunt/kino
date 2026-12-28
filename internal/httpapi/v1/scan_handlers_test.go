package v1

import (
	"context"
	"encoding/json"
	"kino/internal/scanner"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino/internal/store/sqlite"
)

func TestScanAPIIndexesMovieAndReportsCompletion(t *testing.T) {
	store, handler := newUS1Server(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Example.Movie.2024.mp4"), []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	setup := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	if setup.Code != 201 {
		t.Fatalf("setup=%d %s", setup.Code, setup.Body.String())
	}
	var session *http.Cookie
	for _, c := range setup.Result().Cookies() {
		if c.Name == "kino_session" {
			session = c
		}
	}
	if session == nil {
		t.Fatal("missing session cookie")
	}
	libraryBody, _ := json.Marshal(map[string]string{"name": "Movies", "type": "movies", "rootPath": root})
	created := doJSON(t, handler, http.MethodPost, "/api/v1/libraries", string(libraryBody), session)
	if created.Code != 201 {
		t.Fatalf("library=%d %s", created.Code, created.Body.String())
	}
	var libraryID string
	if err := store.DB.QueryRow("SELECT id FROM libraries WHERE name='Movies'").Scan(&libraryID); err != nil {
		t.Fatal(err)
	}
	started := doJSON(t, handler, http.MethodPost, "/api/v1/libraries/"+libraryID+"/scans", "", session)
	if started.Code != 202 {
		t.Fatalf("scan start=%d %s", started.Code, started.Body.String())
	}
	var scan sqlite.Scan
	if err := json.Unmarshal(started.Body.Bytes(), &scan); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		scan, _ = sqlite.GetScan(context.Background(), store.DB, scan.ID)
		if scan.Status == "completed" || scan.Status == "failed" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if scan.Status != "completed" || scan.FilesSeen != 1 || scan.ItemsCreated != 1 {
		t.Fatalf("scan=%+v", scan)
	}
	var count int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM media_items WHERE library_id=? AND kind='movie'", libraryID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("movie count=%d err=%v", count, err)
	}
	get := doJSON(t, handler, http.MethodGet, "/api/v1/scans/"+scan.ID, "", session)
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "completed") {
		t.Fatalf("scan query=%d %s", get.Code, get.Body.String())
	}
	items := doJSON(t, handler, http.MethodGet, "/api/v1/libraries/"+libraryID+"/items", "", session)
	if items.Code != http.StatusOK || !strings.Contains(items.Body.String(), "Example Movie") || strings.Contains(items.Body.String(), "Example.Movie.2024.mp4") {
		t.Fatalf("admin catalog=%d %s", items.Code, items.Body.String())
	}
}

func TestScanDoesNotClearCatalogWhenRootDisappears(t *testing.T) {
	store, handler := newUS1Server(t)
	root := mustMkdir(t, filepath.Join(t.TempDir(), "media"))
	if err := os.WriteFile(filepath.Join(root, "Kept.Movie.2024.mp4"), []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	setup := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	var session *http.Cookie
	for _, c := range setup.Result().Cookies() {
		if c.Name == "kino_session" {
			session = c
		}
	}
	libraryBody, _ := json.Marshal(map[string]string{"name": "Movies", "type": "movies", "rootPath": root})
	created := doJSON(t, handler, http.MethodPost, "/api/v1/libraries", string(libraryBody), session)
	if created.Code != 201 {
		t.Fatalf("library=%d %s", created.Code, created.Body.String())
	}
	var libraryID string
	if err := store.DB.QueryRow("SELECT id FROM libraries WHERE name='Movies'").Scan(&libraryID); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.ReplaceCatalog(context.Background(), store.DB, libraryID, "first-scan", []scanner.Discovered{{Kind: "movie", Title: "Kept Movie", RelativePath: "Kept.Movie.2024.mp4", ContentType: "video/mp4", ModifiedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	started := doJSON(t, handler, http.MethodPost, "/api/v1/libraries/"+libraryID+"/scans", "", session)
	if started.Code != 202 {
		t.Fatalf("scan start=%d %s", started.Code, started.Body.String())
	}
	var scan sqlite.Scan
	if err := json.Unmarshal(started.Body.Bytes(), &scan); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		scan, _ = sqlite.GetScan(context.Background(), store.DB, scan.ID)
		if scan.Status == "completed" || scan.Status == "failed" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if scan.Status != "failed" || scan.ErrorSummary == "" || scan.FinishedAt == nil {
		t.Fatalf("scan=%+v", scan)
	}
	var count int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM media_items WHERE library_id=? AND kind='movie'", libraryID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("catalog count=%d err=%v", count, err)
	}
}

func TestScanHistoryConflictAndValidation(t *testing.T) {
	store, handler := newUS1Server(t)
	root := t.TempDir()
	setup := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	var session *http.Cookie
	for _, c := range setup.Result().Cookies() {
		if c.Name == "kino_session" {
			session = c
		}
	}
	body, _ := json.Marshal(map[string]string{"name": "Movies", "type": "movies", "rootPath": root})
	if response := doJSON(t, handler, http.MethodPost, "/api/v1/libraries", string(body), session); response.Code != http.StatusCreated {
		t.Fatalf("library=%d %s", response.Code, response.Body.String())
	}
	var libraryID string
	if err := store.DB.QueryRow("SELECT id FROM libraries WHERE name='Movies'").Scan(&libraryID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec("INSERT INTO scans(id,library_id,status) VALUES(?,?,?)", "active-scan", libraryID, "queued"); err != nil {
		t.Fatal(err)
	}
	conflict := doJSON(t, handler, http.MethodPost, "/api/v1/libraries/"+libraryID+"/scans", "", session)
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "scan_active") {
		t.Fatalf("conflict=%d %s", conflict.Code, conflict.Body.String())
	}
	history := doJSON(t, handler, http.MethodGet, "/api/v1/libraries/"+libraryID+"/scans?limit=1", "", session)
	if history.Code != http.StatusOK || !strings.Contains(history.Body.String(), "\"errorSummary\":null") {
		t.Fatalf("history=%d %s", history.Code, history.Body.String())
	}
	if !strings.Contains(history.Body.String(), "\"startedAt\":null") || !strings.Contains(history.Body.String(), "\"finishedAt\":null") {
		t.Fatalf("history timestamps=%s", history.Body.String())
	}
	invalid := doJSON(t, handler, http.MethodGet, "/api/v1/libraries/"+libraryID+"/scans?limit=0", "", session)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid limit=%d %s", invalid.Code, invalid.Body.String())
	}
	missing := doJSON(t, handler, http.MethodGet, "/api/v1/libraries/missing/scans", "", session)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing library=%d %s", missing.Code, missing.Body.String())
	}
}

func TestSuccessfulRescanKeepsStableIDsAndReflectsChanges(t *testing.T) {
	store, handler := newUS1Server(t)
	root := t.TempDir()
	writeMedia := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeMedia("First.Movie.2024.mp4")
	setup := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	var session *http.Cookie
	for _, c := range setup.Result().Cookies() {
		if c.Name == "kino_session" {
			session = c
		}
	}
	body, _ := json.Marshal(map[string]string{"name": "Movies", "type": "movies", "rootPath": root})
	if response := doJSON(t, handler, http.MethodPost, "/api/v1/libraries", string(body), session); response.Code != http.StatusCreated {
		t.Fatalf("library=%d %s", response.Code, response.Body.String())
	}
	var libraryID string
	if err := store.DB.QueryRow("SELECT id FROM libraries WHERE name='Movies'").Scan(&libraryID); err != nil {
		t.Fatal(err)
	}
	run := func() sqlite.Scan {
		t.Helper()
		started := doJSON(t, handler, http.MethodPost, "/api/v1/libraries/"+libraryID+"/scans", "", session)
		if started.Code != http.StatusAccepted {
			t.Fatalf("start=%d %s", started.Code, started.Body.String())
		}
		var scan sqlite.Scan
		if err := json.Unmarshal(started.Body.Bytes(), &scan); err != nil {
			t.Fatal(err)
		}
		return waitForScan(t, store, scan.ID)
	}
	first := run()
	if first.Status != "completed" || first.ItemsCreated != 1 {
		t.Fatalf("first scan=%+v", first)
	}
	var firstItemID string
	if err := store.DB.QueryRow("SELECT id FROM media_items WHERE library_id=? AND kind='movie'", libraryID).Scan(&firstItemID); err != nil {
		t.Fatal(err)
	}
	writeMedia("Second.Movie.2025.mp4")
	second := run()
	if second.Status != "completed" || second.ItemsCreated != 1 || second.ItemsRemoved != 0 {
		t.Fatalf("second scan=%+v", second)
	}
	var stableID string
	if err := store.DB.QueryRow("SELECT id FROM media_items WHERE library_id=? AND title='First Movie'", libraryID).Scan(&stableID); err != nil {
		t.Fatal(err)
	}
	if stableID != firstItemID {
		t.Fatalf("item ID changed from %s to %s", firstItemID, stableID)
	}
	if err := os.Remove(filepath.Join(root, "Second.Movie.2025.mp4")); err != nil {
		t.Fatal(err)
	}
	third := run()
	if third.Status != "completed" || third.ItemsRemoved != 1 {
		t.Fatalf("third scan=%+v", third)
	}
	var remaining int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM media_items WHERE library_id=? AND kind='movie'", libraryID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 1 {
		t.Fatalf("remaining items=%d", remaining)
	}
}

func waitForScan(t *testing.T, store *sqlite.Store, id string) sqlite.Scan {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		scan, err := sqlite.GetScan(context.Background(), store.DB, id)
		if err != nil {
			t.Fatal(err)
		}
		if scan.Status == "completed" || scan.Status == "failed" {
			return scan
		}
		time.Sleep(10 * time.Millisecond)
	}
	scan, err := sqlite.GetScan(context.Background(), store.DB, id)
	if err != nil {
		t.Fatal(err)
	}
	return scan
}

func mustMkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}
