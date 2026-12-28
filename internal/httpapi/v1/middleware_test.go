package v1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestIDAddsHeaderAndContextValue(t *testing.T) {
	var contextID string
	handler := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contextID = RequestIDFromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d", response.Code)
	}
	if contextID == "" || response.Header().Get("X-Request-ID") != contextID {
		t.Fatalf("request ID header/context mismatch: %q / %q", response.Header().Get("X-Request-ID"), contextID)
	}
}

func TestWriteErrorUsesStableJSONShape(t *testing.T) {
	response := httptest.NewRecorder()
	WriteError(response, http.StatusBadRequest, "bad_request", "invalid input", "request-1")
	var body ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusBadRequest || body.Code != "bad_request" || body.RequestID != "request-1" {
		t.Fatalf("unexpected error response: status=%d body=%#v", response.Code, body)
	}
	if response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cache control = %q", response.Header().Get("Cache-Control"))
	}
}

func TestWriteJSONDisablesSharedCaching(t *testing.T) {
	response := httptest.NewRecorder()
	writeJSON(response, http.StatusOK, map[string]bool{"ok": true})
	if response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cache control = %q", response.Header().Get("Cache-Control"))
	}
}
