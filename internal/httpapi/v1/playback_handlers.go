package v1

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"

	"kino/internal/app"
	"kino/internal/auth"
	"kino/internal/store/sqlite"
	"kino/internal/transcode"
)

var hlsSegmentName = regexp.MustCompile(`^seg-([0-9]{5})\.ts$`)

func (a *API) getPlayback(w http.ResponseWriter, r *http.Request) {
	user, ok := a.requirePlaybackUser(w, r)
	if !ok {
		return
	}
	id := r.PathValue("itemID")
	stream, err := (app.PlaybackService{DB: a.db}).Stream(r.Context(), user, id)
	if err != nil {
		a.playbackError(w, r, err)
		return
	}
	defer stream.File.Close()

	directURL := "/api/v1/items/" + id + "/stream"
	response := map[string]any{
		"itemId":      id,
		"recommended": "direct",
		"reason":      "transcoding_disabled",
		"direct": map[string]any{
			"available": true,
			"url":       directURL,
		},
		"hls": map[string]any{
			"available": false,
			"variants":  []transcode.Variant{},
		},
	}
	if a.transcoder == nil || !a.transcoder.Enabled() {
		writeJSON(w, http.StatusOK, response)
		return
	}
	session, err := a.transcoder.CreateSession(r.Context(), user.ID, id, stream)
	if err != nil {
		response["reason"] = "transcode_unavailable"
		writeJSON(w, http.StatusOK, response)
		return
	}
	recommended, reason := transcode.Recommendation(session.Profile)
	response["recommended"] = recommended
	response["reason"] = reason
	response["hls"] = map[string]any{
		"available": true,
		"url":       "/api/v1/playback/" + session.ID + "/master.m3u8",
		"variants":  session.Variants,
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *API) stopPlayback(w http.ResponseWriter, r *http.Request) {
	if err := auth.CheckCSRF(r); err != nil {
		WriteError(w, http.StatusForbidden, "csrf_failed", "invalid CSRF token", RequestIDFromContext(r.Context()))
		return
	}
	session, _, ok := a.requirePlaybackSession(w, r)
	if !ok {
		return
	}
	a.transcoder.Stop(session.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) hlsMaster(w http.ResponseWriter, r *http.Request) {
	session, _, ok := a.requirePlaybackSession(w, r)
	if !ok {
		return
	}
	servePlaylist(w, r, a.transcoder.MasterPlaylist(session))
}

func (a *API) hlsVariant(w http.ResponseWriter, r *http.Request) {
	session, _, ok := a.requirePlaybackSession(w, r)
	if !ok {
		return
	}
	playlist, err := a.transcoder.VariantPlaylist(session, r.PathValue("variant"))
	if err != nil {
		a.transcodeError(w, r, err)
		return
	}
	servePlaylist(w, r, playlist)
}

func (a *API) hlsSegment(w http.ResponseWriter, r *http.Request) {
	session, _, ok := a.requirePlaybackSession(w, r)
	if !ok {
		return
	}
	match := hlsSegmentName.FindStringSubmatch(r.PathValue("segment"))
	if match == nil {
		a.transcodeError(w, r, transcode.ErrNotFound)
		return
	}
	index, err := strconv.Atoi(match[1])
	if err != nil {
		a.transcodeError(w, r, transcode.ErrNotFound)
		return
	}
	segment, err := a.transcoder.Segment(r.Context(), session, r.PathValue("variant"), index)
	if err != nil {
		a.transcodeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Content-Length", strconv.Itoa(len(segment)))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(segment)
}

func (a *API) requirePlaybackSession(w http.ResponseWriter, r *http.Request) (*transcode.Session, sqlite.User, bool) {
	user, ok := a.requirePlaybackUser(w, r)
	if !ok {
		return nil, sqlite.User{}, false
	}
	if a.transcoder == nil {
		a.transcodeError(w, r, transcode.ErrNotFound)
		return nil, sqlite.User{}, false
	}
	session, found := a.transcoder.Lookup(r.PathValue("sessionID"))
	if !found || session.UserID != user.ID {
		a.transcodeError(w, r, transcode.ErrNotFound)
		return nil, sqlite.User{}, false
	}
	if _, err := (app.PlaybackService{DB: a.db}).Item(r.Context(), user, session.ItemID); err != nil {
		a.transcodeError(w, r, transcode.ErrNotFound)
		return nil, sqlite.User{}, false
	}
	return session, user, true
}

func (a *API) requirePlaybackUser(w http.ResponseWriter, r *http.Request) (sqlite.User, bool) {
	if a.db == nil {
		WriteError(w, http.StatusInternalServerError, "configuration_error", "storage is not configured", RequestIDFromContext(r.Context()))
		return sqlite.User{}, false
	}
	if a.sessions != nil {
		if id, err := a.sessions.UserID(r); err == nil {
			user, currentErr := (app.AuthService{DB: a.db}).CurrentUser(r.Context(), id)
			if currentErr == nil {
				return user, true
			}
			if !errors.Is(currentErr, app.ErrUnauthorized) && !errors.Is(currentErr, sqlite.ErrNotFound) {
				WriteError(w, http.StatusInternalServerError, "storage_error", "could not read current user", RequestIDFromContext(r.Context()))
				return sqlite.User{}, false
			}
		}
	}
	if token := app.EmbyAccessToken(r); token != "" {
		user, err := (app.EmbySessions{DB: a.db}).User(r.Context(), token)
		if err == nil {
			return user, true
		}
		if !errors.Is(err, app.ErrUnauthorized) {
			WriteError(w, http.StatusInternalServerError, "storage_error", "could not read current user", RequestIDFromContext(r.Context()))
			return sqlite.User{}, false
		}
	}
	WriteError(w, http.StatusUnauthorized, "unauthorized", "sign in required", RequestIDFromContext(r.Context()))
	return sqlite.User{}, false
}

func servePlaylist(w http.ResponseWriter, r *http.Request, body []byte) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (a *API) transcodeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, transcode.ErrNotFound):
		WriteError(w, http.StatusNotFound, "not_found", "playback resource not found", RequestIDFromContext(r.Context()))
	case errors.Is(err, transcode.ErrBusy):
		WriteError(w, http.StatusServiceUnavailable, "transcode_busy", "transcoding capacity is temporarily busy", RequestIDFromContext(r.Context()))
	case errors.Is(err, transcode.ErrDisabled):
		WriteError(w, http.StatusServiceUnavailable, "transcoding_disabled", "transcoding is disabled", RequestIDFromContext(r.Context()))
	default:
		WriteError(w, http.StatusServiceUnavailable, "transcode_failed", "could not prepare playback segment", RequestIDFromContext(r.Context()))
	}
}
