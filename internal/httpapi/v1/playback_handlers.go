package v1

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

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
	options, err := playbackOptionsFromQuery(r.URL.Query())
	if err != nil {
		a.transcodeError(w, r, err)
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
		"selectedAudio":    nil,
		"selectedSubtitle": nil,
		"audioTracks":      []transcode.AudioTrack{},
		"subtitleTracks":   []transcode.SubtitleTrack{},
		"subtitles": map[string]any{
			"available": false,
			"url":       "",
			"hlsUrl":    "",
		},
	}
	if a.transcoder == nil || !a.transcoder.Enabled() {
		if options.AudioTrackID != "" || (options.SubtitleSpecified && !options.SubtitleDisabled) {
			a.transcodeError(w, r, transcode.ErrInvalidTrack)
			return
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	session, err := a.transcoder.CreateSessionWithOptions(r.Context(), user.ID, id, stream, options)
	if err != nil {
		if errors.Is(err, transcode.ErrInvalidTrack) {
			a.transcodeError(w, r, err)
			return
		}
		response["reason"] = "transcode_unavailable"
		writeJSON(w, http.StatusOK, response)
		return
	}
	recommended, reason := session.Recommendation()
	response["recommended"] = recommended
	response["reason"] = reason
	response["hls"] = map[string]any{
		"available": true,
		"url":       "/api/v1/playback/" + session.ID + "/master.m3u8",
		"variants":  session.Variants,
	}
	response["selectedAudio"] = nullableString(session.SelectedAudioID)
	response["selectedSubtitle"] = nullableString(session.SelectedSubtitleID)
	response["audioTracks"] = session.Profile.AudioTracks
	response["subtitleTracks"] = session.Profile.SubtitleTracks
	if session.SelectedSubtitleID != "" {
		base := "/api/v1/playback/" + session.ID + "/subtitles/" + session.SelectedSubtitleID
		response["subtitles"] = map[string]any{
			"available": true,
			"url":       base + ".vtt",
			"hlsUrl":    base + "/index.m3u8",
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func playbackOptionsFromQuery(query url.Values) (transcode.PlaybackOptions, error) {
	var options transcode.PlaybackOptions
	if query.Has("audio") {
		options.AudioTrackID = strings.TrimSpace(query.Get("audio"))
		if options.AudioTrackID == "" {
			return transcode.PlaybackOptions{}, transcode.ErrInvalidTrack
		}
	}
	if query.Has("subtitle") {
		options.SubtitleSpecified = true
		value := strings.TrimSpace(query.Get("subtitle"))
		switch {
		case value == "":
			return transcode.PlaybackOptions{}, transcode.ErrInvalidTrack
		case strings.EqualFold(value, "none"):
			options.SubtitleDisabled = true
		default:
			options.SubtitleTrackID = value
		}
	}
	return options, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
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

func (a *API) playbackResource(w http.ResponseWriter, r *http.Request) {
	session, _, ok := a.requirePlaybackSession(w, r)
	if !ok {
		return
	}
	resource := strings.TrimPrefix(r.PathValue("resource"), "/")
	parts := strings.Split(resource, "/")
	for _, part := range parts {
		if part == "" {
			a.transcodeError(w, r, transcode.ErrNotFound)
			return
		}
	}
	switch {
	case len(parts) == 1 && parts[0] == "master.m3u8":
		servePlaylist(w, r, a.transcoder.MasterPlaylist(session))
	case len(parts) == 2 && parts[1] == "index.m3u8":
		playlist, err := a.transcoder.VariantPlaylist(session, parts[0])
		if err != nil {
			a.transcodeError(w, r, err)
			return
		}
		servePlaylist(w, r, playlist)
	case len(parts) == 2 && parts[0] == "subtitles" && strings.HasSuffix(parts[1], ".vtt"):
		subtitle, err := a.transcoder.SubtitleWebVTT(r.Context(), session, strings.TrimSuffix(parts[1], ".vtt"))
		if err != nil {
			a.transcodeError(w, r, err)
			return
		}
		serveWebVTT(w, r, subtitle)
	case len(parts) == 2:
		match := hlsSegmentName.FindStringSubmatch(parts[1])
		if match == nil {
			a.transcodeError(w, r, transcode.ErrNotFound)
			return
		}
		index, err := strconv.Atoi(match[1])
		if err != nil {
			a.transcodeError(w, r, transcode.ErrNotFound)
			return
		}
		segment, err := a.transcoder.Segment(r.Context(), session, parts[0], index)
		if err != nil {
			a.transcodeError(w, r, err)
			return
		}
		serveTS(w, r, segment)
	case len(parts) == 3 && parts[0] == "subtitles" && parts[2] == "index.m3u8":
		playlist, err := a.transcoder.SubtitlePlaylist(session, parts[1])
		if err != nil {
			a.transcodeError(w, r, err)
			return
		}
		servePlaylist(w, r, playlist)
	case len(parts) == 3 && parts[0] == "subtitles" && parts[2] == "00000.vtt":
		subtitle, err := a.transcoder.SubtitleSegment(r.Context(), session, parts[1])
		if err != nil {
			a.transcodeError(w, r, err)
			return
		}
		serveWebVTT(w, r, subtitle)
	default:
		a.transcodeError(w, r, transcode.ErrNotFound)
	}
}

func serveTS(w http.ResponseWriter, r *http.Request, segment []byte) {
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

func serveWebVTT(w http.ResponseWriter, r *http.Request, body []byte) {
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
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
	case errors.Is(err, transcode.ErrInvalidTrack):
		WriteError(w, http.StatusBadRequest, "invalid_track", "requested playback track is not available", RequestIDFromContext(r.Context()))
	case errors.Is(err, transcode.ErrBusy):
		WriteError(w, http.StatusServiceUnavailable, "transcode_busy", "transcoding capacity is temporarily busy", RequestIDFromContext(r.Context()))
	case errors.Is(err, transcode.ErrDisabled):
		WriteError(w, http.StatusServiceUnavailable, "transcoding_disabled", "transcoding is disabled", RequestIDFromContext(r.Context()))
	default:
		WriteError(w, http.StatusServiceUnavailable, "transcode_failed", "could not prepare playback segment", RequestIDFromContext(r.Context()))
	}
}
