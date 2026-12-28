package web

import (
	"database/sql"
	"embed"
	"io/fs"
	"net/http"

	"kino/internal/app"
	"kino/internal/auth"
)

//go:embed static/*
var assets embed.FS

type handler struct {
	db       *sql.DB
	sessions *auth.SessionManager
}

func NewHandler(db *sql.DB, sessions *auth.SessionManager) http.Handler {
	h := handler{db: db, sessions: sessions}
	mux := http.NewServeMux()
	staticFS, _ := fs.Sub(assets, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))
	mux.HandleFunc("GET /{$}", h.home)
	mux.HandleFunc("GET /libraries", h.catalogPage)
	mux.HandleFunc("GET /libraries/{libraryID}", h.catalogPage)
	mux.HandleFunc("GET /items/{itemID}", h.catalogPage)
	mux.HandleFunc("GET /items/{itemID}/play", h.playerPage)
	mux.HandleFunc("GET /setup", h.setup)
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) { h.setCSRF(w); h.render(w) })
	mux.HandleFunc("GET /admin/libraries", h.adminLibraries)
	mux.HandleFunc("GET /admin/users", h.adminUsers)
	return mux
}

func (h handler) render(w http.ResponseWriter) {
	content, err := assets.ReadFile("static/ui/index.html")
	if err != nil {
		http.Error(w, "page unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(content)
}
func (h handler) home(w http.ResponseWriter, r *http.Request) {
	required, err := (app.SetupService{DB: h.db}).Required(r.Context())
	if err != nil {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	if required {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if id, err := h.sessions.UserID(r); err == nil {
		if _, err := (app.AuthService{DB: h.db}).CurrentUser(r.Context(), id); err == nil {
			http.Redirect(w, r, "/libraries", http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
func (h handler) setup(w http.ResponseWriter, r *http.Request) {
	required, err := (app.SetupService{DB: h.db}).Required(r.Context())
	if err != nil {
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	if !required {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	h.setCSRF(w)
	h.render(w)
}

func (h handler) setCSRF(w http.ResponseWriter) {
	if h.sessions == nil {
		return
	}
	if token, err := auth.NewCSRFToken(); err == nil {
		auth.SetCSRF(w, token, h.sessions.SecureCookies())
	}
}
func (h handler) adminLibraries(w http.ResponseWriter, r *http.Request) {
	if h.sessions == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, err := h.sessions.UserID(r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_, err = (app.Authorizer{DB: h.db}).RequireAdministratorID(r.Context(), id)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	h.setCSRF(w)
	h.render(w)
}
