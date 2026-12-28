package v1

import (
	"errors"
	"kino/internal/app"
	"kino/internal/store/sqlite"
	"net/http"
)

func (a *API) getArtwork(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	file, kind, etag, err := (app.CatalogService{DB: a.db}).Artwork(r.Context(), user, r.PathValue("itemID"))
	if errors.Is(err, sqlite.ErrNotFound) {
		WriteError(w, 404, "not_found", "artwork not found", RequestIDFromContext(r.Context()))
		return
	}
	if err != nil {
		WriteError(w, 500, "storage_error", "could not read artwork", RequestIDFromContext(r.Context()))
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "storage_error", "could not read artwork", RequestIDFromContext(r.Context()))
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "artwork", info.ModTime(), file)
}
