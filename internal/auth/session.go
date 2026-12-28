package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	minimumSessionSecretBytes = 32
	sessionCookieName         = "kino_session"
	sessionTTL                = 30 * 24 * time.Hour
)

type SessionManager struct {
	secret []byte
	secure bool
	ttl    time.Duration
	now    func() time.Time
}

func NewSessionManager(secret []byte, secureCookies bool) (*SessionManager, error) {
	if len(secret) < minimumSessionSecretBytes {
		return nil, errors.New("session signing secret must contain at least 32 bytes")
	}
	return &SessionManager{
		secret: append([]byte(nil), secret...),
		secure: secureCookies,
		ttl:    sessionTTL,
		now:    time.Now,
	}, nil
}

func (m *SessionManager) Issue(userID string) (*http.Cookie, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("user ID must not be empty")
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	expiresAt := m.now().Add(m.ttl)
	payload := userID + "|" + strconv.FormatInt(expiresAt.Unix(), 10) + "|" + base64.RawURLEncoding.EncodeToString(nonce)
	encodedPayload := base64.RawURLEncoding.EncodeToString([]byte(payload))
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write([]byte(encodedPayload))
	value := encodedPayload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(m.ttl.Seconds()),
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
	}, nil
}

func (m *SessionManager) Set(w http.ResponseWriter, userID string) error {
	cookie, err := m.Issue(userID)
	if err != nil {
		return err
	}
	http.SetCookie(w, cookie)
	return nil
}

func (m *SessionManager) UserID(r *http.Request) (string, error) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return "", errors.New("session cookie is missing")
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 2 {
		return "", errors.New("session cookie is malformed")
	}
	providedMAC, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", errors.New("session cookie signature is malformed")
	}
	mac := hmac.New(sha256.New, m.secret)
	_, _ = mac.Write([]byte(parts[0]))
	expectedMAC := mac.Sum(nil)
	if subtle.ConstantTimeCompare(providedMAC, expectedMAC) != 1 {
		return "", errors.New("session cookie signature is invalid")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", errors.New("session cookie payload is malformed")
	}
	fields := strings.Split(string(payload), "|")
	if len(fields) != 3 || fields[0] == "" || fields[2] == "" {
		return "", errors.New("session cookie payload is malformed")
	}
	expiresAt, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || !m.now().Before(time.Unix(expiresAt, 0)) {
		return "", errors.New("session has expired")
	}
	return fields[0], nil
}

func (m *SessionManager) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (m *SessionManager) SecureCookies() bool { return m.secure }
