package web

import (
	"context"
	"kino/internal/auth"
	"kino/internal/store/sqlite"
	"kino/migrations"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFirstRunPagesAndStaticAssets(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := sqlite.Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	sessions, err := auth.NewSessionManager([]byte(strings.Repeat("s", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(store.DB, sessions)
	setup := httptest.NewRecorder()
	handler.ServeHTTP(setup, httptest.NewRequest(http.MethodGet, "/setup", nil))
	if setup.Code != 200 || !strings.Contains(setup.Body.String(), "/static/ui/app.js") {
		t.Fatalf("setup page status=%d", setup.Code)
	}
	if setup.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("setup page cache control = %q", setup.Header().Get("Cache-Control"))
	}
	if len(setup.Result().Cookies()) != 1 || setup.Result().Cookies()[0].Name != "kino_csrf" {
		t.Fatal("setup page did not set CSRF cookie")
	}
	root := httptest.NewRecorder()
	handler.ServeHTTP(root, httptest.NewRequest(http.MethodGet, "/", nil))
	if root.Code != http.StatusSeeOther || root.Header().Get("Location") != "/setup" {
		t.Fatalf("root redirect=%d %q", root.Code, root.Header().Get("Location"))
	}
	asset := httptest.NewRecorder()
	handler.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/static/ui/app.js", nil))
	if asset.Code != 200 || !strings.Contains(asset.Body.String(), "X-CSRF-Token") {
		t.Fatalf("static JS status=%d", asset.Code)
	}
}

func TestCatalogPagesRequireVisibleResources(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := sqlite.Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	sessions, err := auth.NewSessionManager([]byte(strings.Repeat("p", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sqlite.CreateFirstAdministrator(context.Background(), store.DB, "admin", "unused-hash")
	if err != nil {
		t.Fatal(err)
	}
	library, err := sqlite.CreateLibrary(context.Background(), store.DB, "Movies", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(`INSERT INTO media_items(id,library_id,kind,title,sort_title,metadata_source,created_at,updated_at) VALUES('movie-1',?,'movie','Film','film','filename',?,?)`, library.ID, time.Now().UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	adminSession := pageSession(t, sessions, admin.ID)
	viewer, err := sqlite.CreateUser(context.Background(), store.DB, "viewer", "unused-hash", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	viewerSession := pageSession(t, sessions, viewer.ID)
	h := NewHandler(store.DB, sessions)
	tests := []struct {
		name, path string
		session    *http.Cookie
		status     int
		body       string
	}{
		{"library browse", "/libraries/" + library.ID, adminSession, 200, "/static/ui/app.js"},
		{"item detail", "/items/movie-1", adminSession, 200, "/static/ui/app.js"},
		{"player", "/items/movie-1/play", adminSession, 200, "/static/ui/app.js"},
		{"ungranted library hidden", "/libraries/" + library.ID, viewerSession, 404, "404 page not found"},
		{"ungranted item hidden", "/items/movie-1", viewerSession, 404, "404 page not found"},
		{"ungranted player hidden", "/items/movie-1/play", viewerSession, 404, "404 page not found"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, test.path, nil)
			req.AddCookie(test.session)
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != test.status || !strings.Contains(res.Body.String(), test.body) {
				t.Fatalf("status=%d body=%q", res.Code, res.Body.String())
			}
		})
	}
	for _, path := range []string{"/libraries", "/items/movie-1", "/items/movie-1/play"} {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/login" {
			t.Fatalf("anonymous %s => %d %s", path, res.Code, res.Header().Get("Location"))
		}
	}
}

func TestAdminUsersPageAuthorizationAndAssets(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := sqlite.Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	sessions, err := auth.NewSessionManager([]byte(strings.Repeat("u", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := sqlite.CreateFirstAdministrator(context.Background(), store.DB, "admin", "unused-hash")
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := sqlite.CreateUser(context.Background(), store.DB, "viewer", "unused-hash", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	adminSession := pageSession(t, sessions, admin.ID)
	viewerSession := pageSession(t, sessions, viewer.ID)
	h := NewHandler(store.DB, sessions)

	page := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	req.AddCookie(adminSession)
	h.ServeHTTP(page, req)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "/static/ui/app.js") {
		t.Fatalf("admin users page=%d %q", page.Code, page.Body.String())
	}
	if len(page.Result().Cookies()) == 0 {
		t.Fatal("admin users page did not set a CSRF cookie")
	}

	asset := httptest.NewRecorder()
	h.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/static/ui/app.js", nil))
	if asset.Code != http.StatusOK || !strings.Contains(asset.Body.String(), "libraryIds") {
		t.Fatalf("admin users script=%d", asset.Code)
	}

	for _, test := range []struct {
		name    string
		path    string
		session *http.Cookie
	}{
		{"anonymous", "/admin/users", nil},
		{"viewer", "/admin/users", viewerSession},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			if test.session != nil {
				request.AddCookie(test.session)
			}
			h.ServeHTTP(response, request)
			if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/login" {
				t.Fatalf("%s redirect=%d %q", test.name, response.Code, response.Header().Get("Location"))
			}
		})
	}

	if _, err := store.DB.Exec("UPDATE users SET enabled=0 WHERE id=?", admin.ID); err != nil {
		t.Fatal(err)
	}
	disabled := httptest.NewRecorder()
	disabledRequest := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	disabledRequest.AddCookie(adminSession)
	h.ServeHTTP(disabled, disabledRequest)
	if disabled.Code != http.StatusSeeOther || disabled.Header().Get("Location") != "/login" {
		t.Fatalf("disabled administrator redirect=%d %q", disabled.Code, disabled.Header().Get("Location"))
	}
}

func pageSession(t *testing.T, sessions *auth.SessionManager, userID string) *http.Cookie {
	t.Helper()
	res := httptest.NewRecorder()
	if err := sessions.Set(res, userID); err != nil {
		t.Fatal(err)
	}
	for _, cookie := range res.Result().Cookies() {
		if cookie.Name == "kino_session" {
			return cookie
		}
	}
	t.Fatal("missing session cookie")
	return nil
}
