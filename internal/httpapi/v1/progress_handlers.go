package v1

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"kino/internal/app"
	"kino/internal/auth"
	"kino/internal/media"
	"kino/internal/store/sqlite"
)

func (a *API) getProgress(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	progress, err := (app.ProgressService{DB: a.db}).Get(r.Context(), user, r.PathValue("itemID"))
	if err != nil {
		a.playbackError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, progress)
}

func (a *API) putProgress(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, 403, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return
	}
	var request struct {
		PositionMs *int64
		DurationMs *int64
		Completed  bool
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		WriteError(w, 400, "invalid_json", "request body is invalid", RequestIDFromContext(r.Context()))
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		WriteError(w, 400, "invalid_json", "one JSON object is required", RequestIDFromContext(r.Context()))
		return
	}
	if request.PositionMs == nil || request.DurationMs == nil {
		WriteError(w, 422, "validation_error", "positionMs and durationMs are required integers", RequestIDFromContext(r.Context()))
		return
	}
	progress, err := (app.ProgressService{DB: a.db}).Save(r.Context(), user, r.PathValue("itemID"), app.ProgressUpdate{
		PositionMs: *request.PositionMs,
		DurationMs: *request.DurationMs,
		Completed:  request.Completed,
	})
	if err != nil {
		a.playbackError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, progress)
}

func (a *API) playbackError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, app.ErrUnauthorized):
		WriteError(w, 401, "unauthorized", "sign in required", RequestIDFromContext(r.Context()))
	case errors.Is(err, sqlite.ErrNotFound):
		WriteError(w, 404, "not_found", "playable item not found", RequestIDFromContext(r.Context()))
	case errors.Is(err, app.ErrInvalidProgress):
		WriteError(w, 422, "validation_error", err.Error(), RequestIDFromContext(r.Context()))
	default:
		WriteError(w, 500, "storage_error", "could not read or save playback data", RequestIDFromContext(r.Context()))
	}
}

// continueWatching filters grants before limiting, even for previously viewed titles.
func (a *API) continueWatching(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	rows, err := a.db.QueryContext(r.Context(), `
 SELECT i.id,i.title,i.kind,i.artwork_path IS NOT NULL,p.position_ms,p.duration_ms
 FROM playback_progress p JOIN media_items i ON i.id=p.media_item_id
 JOIN libraries l ON l.id=i.library_id AND l.enabled=1
 WHERE p.user_id=? AND p.state='in_progress' AND p.position_ms>0
 AND (?='administrator' OR EXISTS (SELECT 1 FROM user_library_grants g WHERE g.library_id=l.id AND g.user_id=p.user_id))
 ORDER BY p.updated_at DESC,i.id LIMIT 12`, user.ID, user.Role)
	fail := func() {
		WriteError(w, 500, "storage_error", "could not load progress", RequestIDFromContext(r.Context()))
	}
	if err != nil {
		fail()
		return
	}
	defer rows.Close()
	items := make([]map[string]any, 0)
	for rows.Next() {
		var id, title, kind string
		var art bool
		var pos, dur int64
		if err := rows.Scan(&id, &title, &kind, &art, &pos, &dur); err != nil {
			fail()
			return
		}
		if !art {
			_, _, art = media.CachedPoster(kind, id)
		}
		items = append(items, map[string]any{"id": id, "title": title, "kind": kind, "hasArtwork": art, "positionMs": pos, "durationMs": dur})
	}
	if rows.Err() != nil {
		fail()
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
