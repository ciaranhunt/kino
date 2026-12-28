package v1

import (
	"database/sql"
	"kino/internal/auth"
	"kino/internal/transcode"
	"net/http"
)

type API struct {
	db         *sql.DB
	sessions   *auth.SessionManager
	transcoder *transcode.Manager
}

func NewRouter(db *sql.DB, managers ...*auth.SessionManager) http.Handler {
	var sessions *auth.SessionManager
	if len(managers) > 0 {
		sessions = managers[0]
	}
	return newRouter(db, sessions, nil)
}

func NewRouterWithTranscoder(db *sql.DB, sessions *auth.SessionManager, transcoder *transcode.Manager) http.Handler {
	return newRouter(db, sessions, transcoder)
}

func newRouter(db *sql.DB, sessions *auth.SessionManager, transcoder *transcode.Manager) http.Handler {
	api := &API{db: db, sessions: sessions, transcoder: transcoder}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/healthz", func(w http.ResponseWriter, r *http.Request) {
		if db == nil || db.PingContext(r.Context()) != nil {
			WriteError(w, http.StatusServiceUnavailable, "unavailable", "service storage is unavailable", RequestIDFromContext(r.Context()))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
	})
	api.registerRoutes(mux)
	return mux
}
