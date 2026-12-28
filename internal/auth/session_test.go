package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSessionCookieRoundTripAndAttributes(t *testing.T) {
	manager, err := NewSessionManager([]byte(strings.Repeat("s", 32)), true)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := manager.Issue("user-1")
	if err != nil {
		t.Fatal(err)
	}
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" {
		t.Fatalf("unsafe cookie attributes: %#v", cookie)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(cookie)
	userID, err := manager.UserID(r)
	if err != nil || userID != "user-1" {
		t.Fatalf("UserID() = %q, %v", userID, err)
	}
	cookie.Value += "x"
	r = httptest.NewRequest("GET", "/", nil)
	r.AddCookie(cookie)
	if _, err := manager.UserID(r); err == nil {
		t.Fatal("tampered cookie was accepted")
	}
}

func TestSessionExpires(t *testing.T) {
	manager, _ := NewSessionManager([]byte(strings.Repeat("s", 32)), false)
	now := time.Unix(1_800_000_000, 0)
	manager.now = func() time.Time { return now }
	cookie, err := manager.Issue("user-1")
	if err != nil {
		t.Fatal(err)
	}
	manager.now = func() time.Time { return now.Add(sessionTTL + time.Second) }
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(cookie)
	if _, err := manager.UserID(r); err == nil {
		t.Fatal("expired cookie was accepted")
	}
}

func TestCSRFRequiresMatchingCookieAndHeaderForMutation(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/v1/example", nil)
	if CheckCSRF(r) == nil {
		t.Fatal("expected missing CSRF token to fail")
	}
	token, err := NewCSRFToken()
	if err != nil {
		t.Fatal(err)
	}
	r.AddCookie(&http.Cookie{Name: csrfCookieName, Value: token})
	r.Header.Set(csrfHeaderName, token)
	if err := CheckCSRF(r); err != nil {
		t.Fatal(err)
	}
}
