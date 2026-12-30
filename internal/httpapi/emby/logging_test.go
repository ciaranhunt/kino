package emby

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestLogMetadataIsSafe(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/emby/Items/item?api_key=secret&SearchTerm=private", nil)
	request.Header.Set("X-Emby-Authorization", `MediaBrowser Client="SenPlayer", Device="iPhone", Version="1.2.3", Token="secret"`)
	client, device, version := clientHeaders(request)
	if client != "SenPlayer" || device != "iPhone" || version != "1.2.3" {
		t.Fatalf("headers = %q %q %q", client, device, version)
	}
	if request.URL.Path != "/emby/Items/item" || request.URL.RawQuery == "" {
		t.Fatal("request fixture lost query")
	}
	for _, path := range []string{
		"/System/Info/Public", "/emby/Items/item", "/Items/item/Images/Primary", "/Sessions/Playing",
		"/Videos/item/stream.mkv", "/videos/item/stream.mkv", "/emby/videos/item/stream.mkv", "/emby/emby/videos/item/stream.mkv",
	} {
		if !isEmbyPath(path) {
			t.Fatalf("path not classified as Emby: %s", path)
		}
	}
}

func TestRequestLogCapturesStatusWithoutChangingResponse(t *testing.T) {
	called := false
	handler := RequestLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNotFound)
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/Items/missing?api_key=secret", nil))
	if !called || response.Code != http.StatusNotFound {
		t.Fatalf("called=%v status=%d", called, response.Code)
	}
}
