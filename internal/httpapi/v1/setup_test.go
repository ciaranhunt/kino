package v1

import (
	"context"
	"kino/internal/auth"
	"kino/internal/store/sqlite"
	"kino/migrations"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newUS1Server(t *testing.T) (*sqlite.Store, http.Handler) {
	t.Helper()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := sqlite.Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	sessions, err := auth.NewSessionManager([]byte(strings.Repeat("s", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	return store, RequestID(NewRouter(store.DB, sessions))
}

func doJSON(t testing.TB, handler http.Handler, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	csrfResponse := httptest.NewRecorder()
	handler.ServeHTTP(csrfResponse, httptest.NewRequest(http.MethodGet, "/api/v1/setup/status", nil))
	var csrf *http.Cookie
	for _, cookie := range csrfResponse.Result().Cookies() {
		if cookie.Name == "kino_csrf" {
			csrf = cookie
		}
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if csrf != nil {
		req.Header.Set("X-CSRF-Token", csrf.Value)
		req.AddCookie(csrf)
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func TestSetupAndLoginLifecycle(t *testing.T) {
	store, handler := newUS1Server(t)
	status := httptest.NewRecorder()
	handler.ServeHTTP(status, httptest.NewRequest(http.MethodGet, "/api/v1/setup/status", nil))
	if status.Code != 200 || !strings.Contains(status.Body.String(), "setupRequired") {
		t.Fatalf("status: %d %s", status.Code, status.Body.String())
	}
	created := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	if created.Code != 201 {
		t.Fatalf("setup: %d %s", created.Code, created.Body.String())
	}
	if len(created.Result().Cookies()) < 2 {
		t.Fatal("setup did not set session and CSRF cookies")
	}
	var count int
	if err := store.DB.QueryRow("SELECT COUNT(*) FROM users WHERE role='administrator'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("administrator count=%d err=%v", count, err)
	}
	repeat := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"other\",\"password\":\"another secure password\"}")
	if repeat.Code != 409 {
		t.Fatalf("repeat setup status=%d body=%s", repeat.Code, repeat.Body.String())
	}
	login := doJSON(t, handler, http.MethodPost, "/api/v1/session", "{\"username\":\"admin\",\"password\":\"correct horse battery staple\"}")
	if login.Code != 204 {
		t.Fatalf("login status=%d body=%s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("login did not set session cookie")
	}
	me := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.AddCookie(cookies[0])
	handler.ServeHTTP(me, req)
	if me.Code != 200 {
		t.Fatalf("me status=%d body=%s", me.Code, me.Body.String())
	}
	bad := doJSON(t, handler, http.MethodPost, "/api/v1/session", "{\"username\":\"admin\",\"password\":\"incorrect password\"}")
	if bad.Code != 401 {
		t.Fatalf("bad login status=%d", bad.Code)
	}
}

func TestSetupValidatesInput(t *testing.T) {
	_, handler := newUS1Server(t)
	response := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"\",\"password\":\"short\"}")
	if response.Code != 422 {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	unicodeShort := doJSON(t, handler, http.MethodPost, "/api/v1/setup", "{\"username\":\"admin\",\"password\":\"密码密码\"}")
	if unicodeShort.Code != 422 {
		t.Fatalf("multibyte short password status=%d body=%s", unicodeShort.Code, unicodeShort.Body.String())
	}
}
