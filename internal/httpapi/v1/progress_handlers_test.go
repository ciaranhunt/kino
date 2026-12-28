package v1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kino/internal/store/sqlite"
)

func TestProgressAPIValidationIsolationAndAuthorization(t *testing.T) {
	s, id, _ := streamFixture(t)
	path := "/api/v1/items/" + id + "/progress"
	alice := s.viewer(t, "progress-alice", true)
	bob := s.viewer(t, "progress-bob", true)
	denied := s.viewer(t, "progress-denied", false)
	if r := getJSON(t, s.handler, path, nil); r.Code != 401 {
		t.Fatalf("anonymous=%d", r.Code)
	}
	if r := getJSON(t, s.handler, path, denied); r.Code != 404 {
		t.Fatalf("denied=%d", r.Code)
	}
	for _, cookie := range []*http.Cookie{alice, bob} {
		res := getJSON(t, s.handler, path, cookie)
		var progress sqlite.PlaybackProgress
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &progress) != nil || progress.PositionMs != 0 || progress.UpdatedAt != nil {
			t.Fatalf("new=%d %s", res.Code, res.Body.String())
		}
	}
	res := doJSON(t, s.handler, "PUT", path, `{"positionMs":3000,"durationMs":10000}`, alice)
	if res.Code != 200 {
		t.Fatalf("save=%d %s", res.Code, res.Body.String())
	}
	var saved sqlite.PlaybackProgress
	if json.Unmarshal(res.Body.Bytes(), &saved) != nil || saved.PositionMs != 3000 || saved.Completed || saved.UpdatedAt == nil {
		t.Fatalf("saved=%s", res.Body.String())
	}
	other := getJSON(t, s.handler, path, bob)
	if json.Unmarshal(other.Body.Bytes(), &saved) != nil || saved.PositionMs != 0 {
		t.Fatalf("other=%s", other.Body.String())
	}
	for _, test := range []struct {
		body   string
		status int
	}{
		{`{}`, 422},
		{`{"positionMs":null,"durationMs":10}`, 422},
		{`{"positionMs":-1,"durationMs":10}`, 422},
		{`{"positionMs":11,"durationMs":10}`, 422},
		{`{"positionMs":1,"durationMs":-1}`, 422},
		{`{"positionMs":1.5,"durationMs":10}`, 400},
		{`{"positionMs":9223372036854775808,"durationMs":10}`, 400},
		{`{"positionMs":1,"durationMs":10,"userId":"other"}`, 400},
		{`{"positionMs":1,"durationMs":10} {}`, 400},
	} {
		res := doJSON(t, s.handler, "PUT", path, test.body, alice)
		if res.Code != test.status {
			t.Fatalf("%s => %d %s", test.body, res.Code, res.Body.String())
		}
	}
	for _, body := range []string{`{"positionMs":10000,"durationMs":10000}`, `{"positionMs":3000,"durationMs":10000,"completed":true}`} {
		res := doJSON(t, s.handler, "PUT", path, body, alice)
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &saved) != nil || !saved.Completed {
			t.Fatalf("completed=%d %s", res.Code, res.Body.String())
		}
	}
	request := httptest.NewRequest("PUT", path, strings.NewReader(`{"positionMs":1,"durationMs":10}`))
	request.AddCookie(alice)
	response := httptest.NewRecorder()
	s.handler.ServeHTTP(response, request)
	if response.Code != 403 {
		t.Fatalf("without CSRF=%d", response.Code)
	}
	if _, err := s.store.DB.Exec("DELETE FROM user_library_grants"); err != nil {
		t.Fatal(err)
	}
	if res := doJSON(t, s.handler, "PUT", path, `{"positionMs":1,"durationMs":10}`, alice); res.Code != 404 {
		t.Fatalf("revoked save=%d", res.Code)
	}
	if _, err := s.store.DB.Exec("UPDATE users SET enabled=0 WHERE name='progress-alice'"); err != nil {
		t.Fatal(err)
	}
	if res := getJSON(t, s.handler, path, alice); res.Code != 401 {
		t.Fatalf("disabled read=%d", res.Code)
	}
}

func TestContinueWatching(t *testing.T) {
	s, id, _ := streamFixture(t)
	path := "/api/v1/continue-watching"
	if getJSON(t, s.handler, path, nil).Code != 401 {
		t.Fatal("anonymous list")
	}
	alice, bob := s.viewer(t, "resume-one", true), s.viewer(t, "resume-two", true)
	doJSON(t, s.handler, "PUT", "/api/v1/items/"+id+"/progress", `{"positionMs":3000,"durationMs":10000}`, alice)
	check := func(cookie *http.Cookie, want bool) {
		t.Helper()
		r := getJSON(t, s.handler, path, cookie)
		if r.Code != 200 || strings.Contains(r.Body.String(), id) != want {
			t.Fatalf("list=%d %s", r.Code, r.Body.String())
		}
	}
	check(alice, true)
	check(bob, false)
	if _, err := s.store.DB.Exec("DELETE FROM user_library_grants WHERE library_id=?", s.libraryID); err != nil {
		t.Fatal(err)
	}
	check(alice, false)
}
