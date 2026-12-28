package v1

import (
	"errors"
	"kino/internal/app"
	"kino/internal/store/sqlite"
	"net/http"
)

func (a *API) getItem(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	item, err := (app.CatalogService{DB: a.db}).Detail(r.Context(), user, r.PathValue("itemID"))
	if errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 404, "not_found", "media item not found", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not read media item", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, 200, item)
}

func (a *API) listItemFiles(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok || !requireAdmin(w, r, user) {
		return
	}
	files, err := (app.CatalogService{DB: a.db}).Files(r.Context(), user, r.PathValue("itemID"))
	if errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 404, "not_found", "media item not found", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not read media file paths", RequestIDFromContext(r.Context()))
		return
	}
	writeJSON(w, 200, map[string]any{"items": files})
}
