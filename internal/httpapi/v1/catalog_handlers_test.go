package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino/internal/auth"
	"kino/internal/scanner"
	"kino/internal/store/sqlite"
	"kino/migrations"
)

type catalogTestServer struct {
	store     *sqlite.Store
	handler   http.Handler
	sessions  *auth.SessionManager
	admin     *http.Cookie
	libraryID string
}

func newCatalogTestServer(t testing.TB) *catalogTestServer {
	return newCatalogTestServerAt(t, ":memory:")
}

func newCatalogTestServerAt(t testing.TB, databasePath string) *catalogTestServer {
	t.Helper()
	store, err := sqlite.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := sqlite.Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	sessions, err := auth.NewSessionManager([]byte(strings.Repeat("c", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	handler := RequestID(NewRouter(store.DB, sessions))
	setup := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	var admin *http.Cookie
	for _, c := range setup.Result().Cookies() {
		if c.Name == "kino_session" {
			admin = c
		}
	}
	if setup.Code != 201 || admin == nil {
		t.Fatalf("setup=%d %s", setup.Code, setup.Body.String())
	}
	root := t.TempDir()
	body, _ := json.Marshal(map[string]string{"name": "Catalog", "type": "series", "rootPath": root})
	created := doJSON(t, handler, http.MethodPost, "/api/v1/libraries", string(body), admin)
	var library struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &library); err != nil || created.Code != 201 {
		t.Fatalf("library=%d %s err=%v", created.Code, created.Body.String(), err)
	}
	items := []scanner.Discovered{
		{Kind: "movie", Title: "Beta Film", RelativePath: "Beta.Film.2020.mkv", ContentType: "video/x-matroska", ModifiedAt: time.Now()},
		{Kind: "movie", Title: "Alpha Film", RelativePath: "Alpha.Film.2019.mkv", ContentType: "video/x-matroska", ModifiedAt: time.Now()},
		{Kind: "episode", Title: "Pilot", SeriesTitle: "Show", SeasonNumber: 1, EpisodeNumber: 1, RelativePath: filepath.Join("Show", "Show.S01E01.mkv"), ContentType: "video/x-matroska", ModifiedAt: time.Now()},
	}
	if _, err := sqlite.ReplaceCatalog(context.Background(), store.DB, library.ID, "scan-1", items); err != nil {
		t.Fatal(err)
	}
	return &catalogTestServer{store: store, handler: handler, sessions: sessions, admin: admin, libraryID: library.ID}
}
func (s *catalogTestServer) viewer(t *testing.T, name string, grant bool) *http.Cookie {
	t.Helper()
	user, err := sqlite.CreateUser(context.Background(), s.store.DB, name, "not-used", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	if grant {
		if _, err := s.store.DB.Exec("INSERT INTO user_library_grants(user_id,library_id) VALUES(?,?)", user.ID, s.libraryID); err != nil {
			t.Fatal(err)
		}
	}
	res := httptest.NewRecorder()
	if err := s.sessions.Set(res, user.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Result().Cookies() {
		if c.Name == "kino_session" {
			return c
		}
	}
	t.Fatal("missing viewer session")
	return nil
}
func getJSON(t *testing.T, handler http.Handler, path string, session *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if session != nil {
		req.AddCookie(session)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func TestHomeShowsNewlyAddedTitlesFirst(t *testing.T) {
	s := newCatalogTestServer(t)
	if _, err := s.store.DB.Exec(`UPDATE media_items SET created_at=CASE WHEN title='Beta Film' THEN '2026-01-01T00:00:00Z' ELSE '2025-01-01T00:00:00Z' END`); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/libraries/" + s.libraryID + "/items?sort=recent&limit=1"
	result := getJSON(t, s.handler, path, s.admin)
	var page sqlite.CatalogPage
	if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].Title != "Beta Film" {
		t.Fatalf("homepage=%d %s", result.Code, result.Body.String())
	}
	if result := getJSON(t, s.handler, path, s.viewer(t, "ungranted", false)); result.Code != 404 {
		t.Fatalf("ungranted library status=%d", result.Code)
	}
}

func TestCatalogPaginationSearchAndHierarchy(t *testing.T) {
	s := newCatalogTestServer(t)
	first := getJSON(t, s.handler, "/api/v1/libraries/"+s.libraryID+"/items?limit=1", s.admin)
	var page sqlite.CatalogPage
	if first.Code != 200 || json.Unmarshal(first.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].Title != "Alpha Film" || page.NextCursor == nil {
		t.Fatalf("first page=%d %s", first.Code, first.Body.String())
	}
	second := getJSON(t, s.handler, "/api/v1/libraries/"+s.libraryID+"/items?limit=1&cursor="+url.QueryEscape(*page.NextCursor), s.admin)
	if second.Code != 200 || !strings.Contains(second.Body.String(), "Beta Film") {
		t.Fatalf("second page=%d %s", second.Code, second.Body.String())
	}
	search := getJSON(t, s.handler, "/api/v1/libraries/"+s.libraryID+"/items?query=%20bEtA%20", s.admin)
	if search.Code != 200 || !strings.Contains(search.Body.String(), "Beta Film") || strings.Contains(search.Body.String(), "Alpha Film") {
		t.Fatalf("search=%d %s", search.Code, search.Body.String())
	}
	var seriesID string
	if err := s.store.DB.QueryRow("SELECT id FROM media_items WHERE library_id=? AND kind='series'", s.libraryID).Scan(&seriesID); err != nil {
		t.Fatal(err)
	}
	detail := getJSON(t, s.handler, "/api/v1/items/"+seriesID, s.admin)
	var series sqlite.MediaItem
	if detail.Code != 200 || json.Unmarshal(detail.Body.Bytes(), &series) != nil || len(series.Children) != 1 || series.Children[0].Kind != "season" {
		t.Fatalf("series detail=%d %s", detail.Code, detail.Body.String())
	}
	season := getJSON(t, s.handler, "/api/v1/items/"+series.Children[0].ID, s.admin)
	var seasonItem sqlite.MediaItem
	if season.Code != 200 || json.Unmarshal(season.Body.Bytes(), &seasonItem) != nil || len(seasonItem.Children) != 1 || seasonItem.Children[0].Kind != "episode" {
		t.Fatalf("season detail=%d %s", season.Code, season.Body.String())
	}
}

func TestCatalogConcealsUnknownAndUnassignedLibraries(t *testing.T) {
	s := newCatalogTestServer(t)
	if response := getJSON(t, s.handler, "/api/v1/libraries/"+s.libraryID+"/items", nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous catalog=%d", response.Code)
	}
	viewer := s.viewer(t, "viewer-no-grant", false)
	list := getJSON(t, s.handler, "/api/v1/libraries", viewer)
	if list.Code != 200 || strings.Contains(list.Body.String(), s.libraryID) {
		t.Fatalf("visible libraries=%d %s", list.Code, list.Body.String())
	}
	items := getJSON(t, s.handler, "/api/v1/libraries/"+s.libraryID+"/items", viewer)
	if items.Code != 404 {
		t.Fatalf("ungranted list=%d %s", items.Code, items.Body.String())
	}
	var itemID string
	if err := s.store.DB.QueryRow("SELECT id FROM media_items WHERE library_id=? LIMIT 1", s.libraryID).Scan(&itemID); err != nil {
		t.Fatal(err)
	}
	detail := getJSON(t, s.handler, "/api/v1/items/"+itemID, viewer)
	if detail.Code != 404 {
		t.Fatalf("ungranted detail=%d %s", detail.Code, detail.Body.String())
	}
	adminFiles := getJSON(t, s.handler, "/api/v1/items/"+itemID+"/files", viewer)
	if adminFiles.Code != 403 {
		t.Fatalf("viewer file paths=%d %s", adminFiles.Code, adminFiles.Body.String())
	}
	missing := getJSON(t, s.handler, "/api/v1/items/unknown", s.admin)
	if missing.Code != 404 {
		t.Fatalf("unknown item=%d", missing.Code)
	}
}

func TestCatalogValidationAndRevocation(t *testing.T) {
	s := newCatalogTestServer(t)
	viewer := s.viewer(t, "allowed", true)
	base := "/api/v1/libraries/" + s.libraryID
	for _, path := range []string{base, base + "/items"} {
		r := getJSON(t, s.handler, path, viewer)
		if r.Code != 200 || strings.Contains(r.Body.String(), "rootPath") || strings.Contains(r.Body.String(), "relativePath") {
			t.Fatalf("%s: %d %s", path, r.Code, r.Body.String())
		}
	}
	library := getJSON(t, s.handler, base, viewer)
	if library.Code != 200 || strings.Contains(library.Body.String(), "rootPath") {
		t.Fatalf("viewer library: %d %s", library.Code, library.Body.String())
	}
	for _, q := range []string{"limit=0", "limit=101", "limit=oops", "cursor=!", "query=" + strings.Repeat("a", 201)} {
		r := getJSON(t, s.handler, base+"/items?"+q, viewer)
		if r.Code != 400 {
			t.Fatalf("%s: %d", q, r.Code)
		}
	}
	r := getJSON(t, s.handler, base+"/items?query=absent", viewer)
	var page sqlite.CatalogPage
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &page) != nil || len(page.Items) != 0 || page.NextCursor != nil {
		t.Fatalf("empty: %s", r.Body.String())
	}
	r = getJSON(t, s.handler, base+"/items?query=pilot", viewer)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "Pilot") {
		t.Fatalf("nested search: %s", r.Body.String())
	}
	if _, err := s.store.DB.Exec("UPDATE media_items SET title='ÉCOLE   Film' WHERE title='Alpha Film'"); err != nil {
		t.Fatal(err)
	}
	r = getJSON(t, s.handler, base+"/items?query="+url.QueryEscape("école film"), viewer)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "ÉCOLE") {
		t.Fatalf("normalized: %s", r.Body.String())
	}
	var id string
	if err := s.store.DB.QueryRow("SELECT id FROM media_items WHERE kind='movie' LIMIT 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if r := getJSON(t, s.handler, "/api/v1/items/"+id+"/files", s.admin); r.Code != 200 || !strings.Contains(r.Body.String(), "relativePath") {
		t.Fatalf("files: %d %s", r.Code, r.Body.String())
	}
	other, err := sqlite.CreateLibrary(context.Background(), s.store.DB, "Other", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if r := getJSON(t, s.handler, "/api/v1/libraries/"+other.ID+"/items?parentId="+id, s.admin); r.Code != 404 {
		t.Fatalf("cross-library parent: %d", r.Code)
	}
	if _, err := s.store.DB.Exec("DELETE FROM user_library_grants"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{base, base + "/items?query=film", "/api/v1/items/" + id} {
		if r := getJSON(t, s.handler, path, viewer); r.Code != 404 {
			t.Fatalf("revoked %s: %d", path, r.Code)
		}
	}
	if _, err := s.store.DB.Exec("UPDATE users SET enabled=0 WHERE name='allowed'"); err != nil {
		t.Fatal(err)
	}
	if r := getJSON(t, s.handler, base+"/items", viewer); r.Code != 401 {
		t.Fatalf("disabled: %d", r.Code)
	}
}

func TestCatalogPaginationVisitsEveryDuplicateTitle(t *testing.T) {
	s := newCatalogTestServer(t)
	if _, err := s.store.DB.Exec("UPDATE media_items SET sort_title='Same' WHERE parent_id IS NULL"); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/libraries/" + s.libraryID + "/items?limit=1"
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		r := getJSON(t, s.handler, path, s.admin)
		var page sqlite.CatalogPage
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &page) != nil {
			t.Fatalf("page: %d %s", r.Code, r.Body.String())
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatal("duplicate item")
			}
			seen[item.ID] = true
		}
		if page.NextCursor == nil {
			break
		}
		path = "/api/v1/libraries/" + s.libraryID + "/items?limit=1&cursor=" + url.QueryEscape(*page.NextCursor)
	}
	if len(seen) != 3 {
		t.Fatalf("visited %d root items", len(seen))
	}
}
