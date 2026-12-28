package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kino/internal/store/sqlite"
)

type userAPIRecord struct {
	ID         string   `json:"id"`
	Username   string   `json:"username"`
	Role       string   `json:"role"`
	Enabled    bool     `json:"enabled"`
	LibraryIDs []string `json:"libraryIds"`
}

func userCreateBody(username, credential string, libraryIDs []string) string {
	payload, err := json.Marshal(map[string]any{"username": username, "password": credential, "libraryIds": libraryIDs})
	if err != nil {
		panic(err)
	}
	return string(payload)
}

func userSessionCookie(t *testing.T, s *catalogTestServer, userID string) *http.Cookie {
	t.Helper()
	response := httptest.NewRecorder()
	if err := s.sessions.Set(response, userID); err != nil {
		t.Fatal(err)
	}
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "kino_session" {
			return cookie
		}
	}
	t.Fatal("missing user session cookie")
	return nil
}

func userLibrariesBody(t *testing.T, handler http.Handler, cookie *http.Cookie) []string {
	t.Helper()
	response := getJSON(t, handler, "/api/v1/libraries", cookie)
	if response.Code != http.StatusOK {
		t.Fatalf("list libraries=%d %s", response.Code, response.Body.String())
	}
	var body struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	result := make([]string, 0, len(body.Items))
	for _, item := range body.Items {
		result = append(result, item.ID)
	}
	return result
}

func TestUserAdministrationRequiresAdministratorAndCSRF(t *testing.T) {
	s := newCatalogTestServer(t)
	viewer := s.viewer(t, "user-admin-denied", true)
	body := userCreateBody("new-viewer", "a sufficiently long test phrase", []string{s.libraryID})

	if response := getJSON(t, s.handler, "/api/v1/users", nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous list=%d", response.Code)
	}
	if response := getJSON(t, s.handler, "/api/v1/users", viewer); response.Code != http.StatusForbidden {
		t.Fatalf("viewer list=%d", response.Code)
	}
	if response := doJSON(t, s.handler, http.MethodPost, "/api/v1/users", body, viewer); response.Code != http.StatusForbidden {
		t.Fatalf("viewer create=%d", response.Code)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/users", strings.NewReader(body))
	request.AddCookie(s.admin)
	response := httptest.NewRecorder()
	s.handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("create without CSRF=%d", response.Code)
	}
	request = httptest.NewRequest(http.MethodPatch, "/api/v1/users/missing", strings.NewReader(`{"enabled":false}`))
	request.AddCookie(s.admin)
	response = httptest.NewRecorder()
	s.handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("update without CSRF=%d", response.Code)
	}
}

func TestUserCreateGrantChangeDisableAndExistingSession(t *testing.T) {
	s := newCatalogTestServer(t)
	second, err := sqlite.CreateLibrary(context.Background(), s.store.DB, "Second", "movies", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	credential := "family viewing test phrase"
	created := doJSON(t, s.handler, http.MethodPost, "/api/v1/users", userCreateBody("Alice", credential, []string{s.libraryID}), s.admin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create=%d %s", created.Code, created.Body.String())
	}
	var alice userAPIRecord
	if err := json.Unmarshal(created.Body.Bytes(), &alice); err != nil {
		t.Fatal(err)
	}
	if alice.ID == "" || alice.Username != "Alice" || alice.Role != "viewer" || !alice.Enabled || len(alice.LibraryIDs) != 1 || alice.LibraryIDs[0] != s.libraryID {
		t.Fatalf("created user=%+v body=%s", alice, created.Body.String())
	}
	if strings.Contains(created.Body.String(), "argon2id") {
		t.Fatal("user response exposed password hash")
	}
	if response := doJSON(t, s.handler, http.MethodPost, "/api/v1/users", userCreateBody("alice", credential, nil), s.admin); response.Code != http.StatusConflict {
		t.Fatalf("case-insensitive duplicate=%d %s", response.Code, response.Body.String())
	}
	before := getJSON(t, s.handler, "/api/v1/users", s.admin)
	if before.Code != http.StatusOK || strings.Contains(before.Body.String(), "argon2id") || !strings.Contains(before.Body.String(), "Alice") {
		t.Fatalf("list users=%d %s", before.Code, before.Body.String())
	}

	aliceSession := userSessionCookie(t, s, alice.ID)
	if libraries := userLibrariesBody(t, s.handler, aliceSession); len(libraries) != 1 || libraries[0] != s.libraryID {
		t.Fatalf("initial libraries=%v", libraries)
	}
	if response := getJSON(t, s.handler, "/api/v1/libraries/"+s.libraryID+"/items", aliceSession); response.Code != http.StatusOK {
		t.Fatalf("initial catalog=%d", response.Code)
	}
	if response := getJSON(t, s.handler, "/api/v1/libraries/"+second.ID+"/items", aliceSession); response.Code != http.StatusNotFound {
		t.Fatalf("ungranted catalog=%d", response.Code)
	}

	updateBody, _ := json.Marshal(map[string]any{"libraryIds": []string{second.ID}})
	updated := doJSON(t, s.handler, http.MethodPatch, "/api/v1/users/"+alice.ID, string(updateBody), s.admin)
	if updated.Code != http.StatusOK {
		t.Fatalf("update grants=%d %s", updated.Code, updated.Body.String())
	}
	if libraries := userLibrariesBody(t, s.handler, aliceSession); len(libraries) != 1 || libraries[0] != second.ID {
		t.Fatalf("updated libraries=%v", libraries)
	}
	if response := getJSON(t, s.handler, "/api/v1/libraries/"+s.libraryID+"/items", aliceSession); response.Code != http.StatusNotFound {
		t.Fatalf("revoked catalog=%d", response.Code)
	}
	if response := getJSON(t, s.handler, "/api/v1/libraries/"+second.ID+"/items", aliceSession); response.Code != http.StatusOK {
		t.Fatalf("granted catalog=%d", response.Code)
	}
	revokeBody, _ := json.Marshal(map[string]any{"libraryIds": []string{}})
	revoked := doJSON(t, s.handler, http.MethodPatch, "/api/v1/users/"+alice.ID, string(revokeBody), s.admin)
	if revoked.Code != http.StatusOK {
		t.Fatalf("revoke all grants=%d %s", revoked.Code, revoked.Body.String())
	}
	var revokedUser userAPIRecord
	if err := json.Unmarshal(revoked.Body.Bytes(), &revokedUser); err != nil {
		t.Fatal(err)
	}
	if len(revokedUser.LibraryIDs) != 0 {
		t.Fatalf("revoke all grants returned %v", revokedUser.LibraryIDs)
	}
	if libraries := userLibrariesBody(t, s.handler, aliceSession); len(libraries) != 0 {
		t.Fatalf("libraries after full revocation=%v", libraries)
	}
	if response := getJSON(t, s.handler, "/api/v1/libraries/"+second.ID+"/items", aliceSession); response.Code != http.StatusNotFound {
		t.Fatalf("catalog after full revocation=%d", response.Code)
	}
	restored, _ := json.Marshal(map[string]any{"libraryIds": []string{second.ID}})
	if response := doJSON(t, s.handler, http.MethodPatch, "/api/v1/users/"+alice.ID, string(restored), s.admin); response.Code != http.StatusOK {
		t.Fatalf("restore grant=%d %s", response.Code, response.Body.String())
	}

	atomicBody, _ := json.Marshal(map[string]any{"enabled": false, "libraryIds": []string{"missing-library"}})
	if response := doJSON(t, s.handler, http.MethodPatch, "/api/v1/users/"+alice.ID, string(atomicBody), s.admin); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid update=%d %s", response.Code, response.Body.String())
	}
	var enabled int
	if err := s.store.DB.QueryRow("SELECT enabled FROM users WHERE id=?", alice.ID).Scan(&enabled); err != nil || enabled != 1 {
		t.Fatalf("failed update partially disabled user: enabled=%d err=%v", enabled, err)
	}
	if response := getJSON(t, s.handler, "/api/v1/libraries/"+second.ID+"/items", aliceSession); response.Code != http.StatusOK {
		t.Fatalf("failed update removed grant: %d", response.Code)
	}

	var movieID string
	if err := s.store.DB.QueryRow("SELECT id FROM media_items WHERE library_id=? AND kind='movie' LIMIT 1", s.libraryID).Scan(&movieID); err != nil {
		t.Fatal(err)
	}
	disabled := doJSON(t, s.handler, http.MethodPatch, "/api/v1/users/"+alice.ID, `{"enabled":false}`, s.admin)
	if disabled.Code != http.StatusOK {
		t.Fatalf("disable=%d %s", disabled.Code, disabled.Body.String())
	}
	for _, path := range []string{"/api/v1/me", "/api/v1/libraries", "/api/v1/items/" + movieID, "/api/v1/items/" + movieID + "/artwork", "/api/v1/items/" + movieID + "/stream", "/api/v1/items/" + movieID + "/progress"} {
		if response := getJSON(t, s.handler, path, aliceSession); response.Code != http.StatusUnauthorized {
			t.Fatalf("disabled existing session %s=%d", path, response.Code)
		}
	}
	loginBody, _ := json.Marshal(map[string]any{"username": "Alice", "password": credential})
	if response := doJSON(t, s.handler, http.MethodPost, "/api/v1/session", string(loginBody)); response.Code != http.StatusUnauthorized {
		t.Fatalf("disabled login=%d", response.Code)
	}
}

func TestUserCreateAndPatchValidationAndProtectedAdministrator(t *testing.T) {
	s := newCatalogTestServer(t)
	validCredential := "another sufficiently long phrase"
	if response := doJSON(t, s.handler, http.MethodPost, "/api/v1/users", userCreateBody("", validCredential, nil), s.admin); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty username=%d", response.Code)
	}
	if response := doJSON(t, s.handler, http.MethodPost, "/api/v1/users", userCreateBody("short", "too short", nil), s.admin); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("short credential=%d", response.Code)
	}
	badGrant := userCreateBody("unknown-grant", validCredential, []string{"missing-library"})
	if response := doJSON(t, s.handler, http.MethodPost, "/api/v1/users", badGrant, s.admin); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown grant=%d", response.Code)
	}
	var count int
	if err := s.store.DB.QueryRow("SELECT COUNT(*) FROM users WHERE name='unknown-grant'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid grant created user: count=%d err=%v", count, err)
	}
	extra := `{"username":"extra","password":"` + validCredential + `","role":"administrator"}`
	extraRequest := httptest.NewRequest(http.MethodPost, "/api/v1/users", strings.NewReader(extra))
	init := getJSON(t, s.handler, "/api/v1/setup/status", nil)
	for _, cookie := range init.Result().Cookies() {
		extraRequest.AddCookie(cookie)
	}
	for _, cookie := range init.Result().Cookies() {
		if cookie.Name == "kino_csrf" {
			extraRequest.Header.Set("X-CSRF-Token", cookie.Value)
		}
	}
	extraRequest.AddCookie(s.admin)
	extraResponse := httptest.NewRecorder()
	s.handler.ServeHTTP(extraResponse, extraRequest)
	if extraResponse.Code != http.StatusBadRequest {
		t.Fatalf("unknown field=%d %s", extraResponse.Code, extraResponse.Body.String())
	}
	var adminID string
	if err := s.store.DB.QueryRow("SELECT id FROM users WHERE role='administrator'").Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	if response := doJSON(t, s.handler, http.MethodPatch, "/api/v1/users/"+adminID, `{"enabled":false}`, s.admin); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("protect administrator=%d %s", response.Code, response.Body.String())
	}
	if response := doJSON(t, s.handler, http.MethodPatch, "/api/v1/users/"+adminID, `{}`, s.admin); response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty update=%d", response.Code)
	}
	if response := doJSON(t, s.handler, http.MethodPatch, "/api/v1/users/missing", `{"enabled":false}`, s.admin); response.Code != http.StatusNotFound {
		t.Fatalf("missing update=%d", response.Code)
	}
	for _, body := range []string{
		`{"enabled":null}`,
		`{"enabled":"false"}`,
		`{"libraryIds":null}`,
		`{"libraryIds":"missing"}`,
		`{"role":"administrator"}`,
		`{"enabled":false} {"enabled":true}`,
	} {
		request := httptest.NewRequest(http.MethodPatch, "/api/v1/users/"+adminID, strings.NewReader(body))
		init := getJSON(t, s.handler, "/api/v1/setup/status", nil)
		for _, cookie := range init.Result().Cookies() {
			request.AddCookie(cookie)
		}
		for _, cookie := range init.Result().Cookies() {
			if cookie.Name == "kino_csrf" {
				request.Header.Set("X-CSRF-Token", cookie.Value)
			}
		}
		request.AddCookie(s.admin)
		response := httptest.NewRecorder()
		s.handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid PATCH body %s => %d %s", body, response.Code, response.Body.String())
		}
	}
	for _, body := range []string{
		`{"username":"trailing","password":"` + validCredential + `"} {"username":"extra"}`,
		`{"username":"trailing","password":"` + validCredential + `"} trailing`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/users", strings.NewReader(body))
		init := getJSON(t, s.handler, "/api/v1/setup/status", nil)
		for _, cookie := range init.Result().Cookies() {
			request.AddCookie(cookie)
		}
		for _, cookie := range init.Result().Cookies() {
			if cookie.Name == "kino_csrf" {
				request.Header.Set("X-CSRF-Token", cookie.Value)
			}
		}
		request.AddCookie(s.admin)
		response := httptest.NewRecorder()
		s.handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("trailing POST body %s => %d %s", body, response.Code, response.Body.String())
		}
	}
}

func TestCreatedViewerCanAuthenticate(t *testing.T) {
	s := newCatalogTestServer(t)
	credential := "session login verification phrase"
	created := doJSON(t, s.handler, http.MethodPost, "/api/v1/users", userCreateBody("viewer-login", credential, []string{s.libraryID}), s.admin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create=%d %s", created.Code, created.Body.String())
	}
	loginBody, _ := json.Marshal(map[string]any{"username": "viewer-login", "password": credential})
	login := doJSON(t, s.handler, http.MethodPost, "/api/v1/session", string(loginBody))
	if login.Code != http.StatusNoContent {
		t.Fatalf("login=%d %s", login.Code, login.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range login.Result().Cookies() {
		if cookie.Name == "kino_session" {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("login did not issue a session")
	}
	me := getJSON(t, s.handler, "/api/v1/me", session)
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), "viewer-login") {
		t.Fatalf("me=%d %s", me.Code, me.Body.String())
	}
}
