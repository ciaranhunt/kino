package v1

import (
	"encoding/json"
	"errors"
	"kino/internal/app"
	"kino/internal/auth"
	"kino/internal/media"
	"kino/internal/store/sqlite"
	"net/http"
	"strings"
)

type setupRequest struct {
	Username string
	Password string
}
type sessionRequest struct {
	Username string
	Password string
}
type libraryRequest struct {
	Name     string
	Type     string
	RootPath string
}

func (a *API) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/setup/status", a.setupStatus)
	mux.HandleFunc("POST /api/v1/setup", a.setup)
	mux.HandleFunc("POST /api/v1/session", a.login)
	mux.HandleFunc("DELETE /api/v1/session", a.logout)
	mux.HandleFunc("GET /api/v1/me", a.me)
	mux.HandleFunc("GET /api/v1/sync", a.syncStatus)
	mux.HandleFunc("POST /api/v1/sync", a.requestSync)
	mux.HandleFunc("GET /api/v1/continue-watching", a.continueWatching)
	mux.HandleFunc("GET /api/v1/refresh-keys", a.refreshKeys)
	mux.HandleFunc("POST /api/v1/refresh-keys", a.refreshKeys)
	mux.HandleFunc("DELETE /api/v1/refresh-keys/{id}", a.refreshKeys)
	mux.HandleFunc("GET /api/v1/libraries", a.listLibraries)
	mux.HandleFunc("POST /api/v1/libraries", a.createLibrary)
	mux.HandleFunc("GET /api/v1/libraries/{libraryID}", a.getLibrary)
	mux.HandleFunc("GET /api/v1/libraries/{libraryID}/items", a.listLibraryItems)
	mux.HandleFunc("GET /api/v1/libraries/{libraryID}/admin-catalog", a.listAdminLibraryItems)
	mux.HandleFunc("GET /api/v1/items/{itemID}", a.getItem)
	mux.HandleFunc("GET /api/v1/items/{itemID}/artwork", a.getArtwork)
	mux.HandleFunc("GET /api/v1/items/{itemID}/files", a.listItemFiles)
	mux.HandleFunc("GET /api/v1/items/{itemID}/stream", a.getStream)
	mux.HandleFunc("GET /api/v1/items/{itemID}/playback", a.getPlayback)
	mux.HandleFunc("DELETE /api/v1/playback/{sessionID}", a.stopPlayback)
	mux.HandleFunc("GET /api/v1/playback/{sessionID}/{resource...}", a.playbackResource)
	mux.HandleFunc("GET /api/v1/items/{itemID}/progress", a.getProgress)
	mux.HandleFunc("PUT /api/v1/items/{itemID}/progress", a.putProgress)
	mux.HandleFunc("GET /api/v1/users", a.listUsers)
	mux.HandleFunc("POST /api/v1/users", a.createUser)
	mux.HandleFunc("PATCH /api/v1/users/{userID}", a.updateUser)
	mux.HandleFunc("DELETE /api/v1/libraries/{libraryID}", a.deleteLibrary)
	mux.HandleFunc("POST /api/v1/libraries/{libraryID}/scans", a.startScan)
	mux.HandleFunc("GET /api/v1/libraries/{libraryID}/scans", a.listScans)
	mux.HandleFunc("GET /api/v1/scans/{scanID}", a.getScan)
}
func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(target); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_json", "request body is invalid", RequestIDFromContext(r.Context()))
		return false
	}
	return true
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func (a *API) setupStatus(w http.ResponseWriter, r *http.Request) {
	if a.sessions != nil {
		if token, err := auth.NewCSRFToken(); err == nil {
			auth.SetCSRF(w, token, a.sessions.SecureCookies())
		}
	}
	required, err := (app.SetupService{DB: a.db}).Required(r.Context())
	if err != nil {
		WriteError(w, 500, "storage_error", "could not read setup state", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, 200, map[string]bool{"setupRequired": required})
}
func (a *API) setup(w http.ResponseWriter, r *http.Request) {
	if a.sessions == nil {
		WriteError(w, 500, "configuration_error", "sessions are not configured", RequestIDFromContext(r.Context()))
		return
	}
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, 403, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return
	}
	var req setupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !auth.ValidNewPassword(req.Password) || strings.TrimSpace(req.Username) == "" {
		WriteError(w, 422, "validation_error", "username and password are required", RequestIDFromContext(r.Context()))
		return
	}
	user, err := (app.SetupService{DB: a.db}).CreateAdministrator(r.Context(), req.Username, req.Password)
	if errors.Is(err, app.ErrSetupComplete) {
		WriteError(w, 409, "setup_complete", "initial setup is already complete", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "setup_failed", "could not create administrator", RequestIDFromContext(r.Context()))
		return
	}
	_ = a.sessions.Set(w, user.ID)
	if token, e := auth.NewCSRFToken(); e == nil {
		auth.SetCSRF(w, token, a.sessions.SecureCookies())
	}
	writeJSON(w, 201, userJSON(user))
}
func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if a.sessions == nil {
		WriteError(w, 500, "configuration_error", "sessions are not configured", RequestIDFromContext(r.Context()))
		return
	}
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, 403, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return
	}
	var req sessionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	user, err := (app.AuthService{DB: a.db}).Authenticate(r.Context(), req.Username, req.Password)
	if errors.Is(err, app.ErrUnauthorized) {
		WriteError(w, 401, "unauthorized", "invalid credentials", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not verify credentials", RequestIDFromContext(r.Context()))
		return
	}
	_ = a.sessions.Set(w, user.ID)
	if token, e := auth.NewCSRFToken(); e == nil {
		auth.SetCSRF(w, token, a.sessions.SecureCookies())
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusNoContent)
}
func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, 403, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return
	}
	if a.sessions != nil {
		a.sessions.Clear(w)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusNoContent)
}
func (a *API) me(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	writeJSON(w, 200, userJSON(user))
}
func (a *API) requireUser(w http.ResponseWriter, r *http.Request) (sqlite.User, bool) {
	if a.sessions == nil {
		WriteError(w, 500, "configuration_error", "sessions are not configured", RequestIDFromContext(r.Context()))
		return sqlite.User{}, false
	}
	id, err := a.sessions.UserID(r)
	if err != nil {
		WriteError(w, 401, "unauthorized", "sign in required", RequestIDFromContext(r.Context()))
		return sqlite.User{}, false
	}
	user, err := (app.AuthService{DB: a.db}).CurrentUser(r.Context(), id)
	if errors.Is(err, app.ErrUnauthorized) || errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 401, "unauthorized", "sign in required", RequestIDFromContext(r.Context()))
		return sqlite.User{}, false
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not read current user", RequestIDFromContext(r.Context()))
		return sqlite.User{}, false
	}
	return user, true
}
func requireAdmin(w http.ResponseWriter, r *http.Request, user sqlite.User) bool {
	if user.Role != "administrator" {
		WriteError(w, 403, "forbidden", "administrator access required", RequestIDFromContext(r.Context()))
		return false
	}
	return true
}
func userJSON(u sqlite.User) map[string]any {
	return map[string]any{"id": u.ID, "username": u.Name, "role": u.Role, "enabled": u.Enabled}
}
func (a *API) listLibraries(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	items, err := (app.CatalogService{DB: a.db}).ListLibraries(r.Context(), user)
	if err != nil {
		WriteError(w, 500, "storage_error", "could not list libraries", RequestIDFromContext(r.Context()))
		return
	}
	response := map[string]any{"items": librariesJSON(items, user.Role)}
	if version := media.CacheVersion(); version != "" {
		response["artworkVersion"] = version
	}
	writeJSON(w, 200, response)
}
func (a *API) createLibrary(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, 403, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return
	}
	var req libraryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	library, err := (app.LibraryService{DB: a.db}).Create(r.Context(), req.Name, req.Type, req.RootPath)
	if err != nil {
		WriteError(w, 422, "validation_error", err.Error(), RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, 201, libraryJSON(library, true))
}
func (a *API) getLibrary(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	library, err := (app.CatalogService{DB: a.db}).Library(r.Context(), user, r.PathValue("libraryID"))
	if errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 404, "not_found", "library not found", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not read library", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, 200, libraryJSON(library, user.Role == "administrator"))
}
func (a *API) deleteLibrary(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, 403, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return
	}
	err := (app.LibraryService{DB: a.db}).Delete(r.Context(), r.PathValue("libraryID"))
	if errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 404, "not_found", "library not found", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not delete library", RequestIDFromContext(r.Context()))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func librariesJSON(items []sqlite.Library, role string) []map[string]any {
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		result = append(result, libraryJSON(item, role == "administrator"))
	}
	return result
}
func (a *API) listAdminLibraryItems(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	if _, err := (app.LibraryService{DB: a.db}).Get(r.Context(), r.PathValue("libraryID")); errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 404, "not_found", "library not found", RequestIDFromContext(r.Context()))
		return
	} else if err != nil {
		WriteError(w, 500, "storage_error", "could not read library", RequestIDFromContext(r.Context()))
		return
	}
	items, err := (app.LibraryService{DB: a.db}).ListCatalog(r.Context(), r.PathValue("libraryID"))
	if err != nil {
		WriteError(w, 500, "storage_error", "could not list media items", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func libraryJSON(item sqlite.Library, includeRoot bool) map[string]any {
	result := map[string]any{"id": item.ID, "name": item.Name, "type": item.Type}
	if includeRoot {
		result["rootPath"] = item.RootPath
	}
	return result
}
