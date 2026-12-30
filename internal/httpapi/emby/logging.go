package emby

import (
	"log/slog"
	"net/http"
	"regexp"
	"strings"
)

// RequestLog records only routing metadata needed to diagnose client compatibility.
// It deliberately uses URL.Path and never reads request bodies or query values.
func RequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isEmbyPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		writer := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(writer, r)
		client, device, version := clientHeaders(r)
		if client == "" {
			slog.Info("emby request", "method", r.Method, "path", r.URL.Path, "status", writer.status, "user_agent", r.UserAgent())
		} else {
			slog.Info("emby request", "method", r.Method, "path", r.URL.Path, "status", writer.status,
				"client", client, "device", device, "version", version, "user_agent", r.UserAgent())
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func isEmbyPath(path string) bool {
	if strings.HasPrefix(path, "/emby/") || path == "/emby" {
		return true
	}
	for _, prefix := range []string{"/System/", "/system/", "/Users/", "/UserViews", "/Items", "/Shows/", "/Videos/", "/videos/", "/Sessions/", "/Search/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

var clientHeader = regexp.MustCompile(`(?i)(?:^|,)\s*(Client|Device|Version)\s*=\s*"([^"]*)"`)

func clientHeaders(r *http.Request) (client, device, version string) {
	value := r.Header.Get("X-Emby-Authorization")
	if value == "" {
		value = r.Header.Get("Authorization")
	}
	if scheme, rest, ok := strings.Cut(value, " "); ok && (strings.EqualFold(scheme, "emby") || strings.EqualFold(scheme, "mediabrowser")) {
		value = rest
	}
	for _, match := range clientHeader.FindAllStringSubmatch(value, -1) {
		switch strings.ToLower(match[1]) {
		case "client":
			client = match[2]
		case "device":
			device = match[2]
		case "version":
			version = match[2]
		}
	}
	return
}
