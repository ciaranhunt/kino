package emby

import (
	"errors"
	"math"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"kino/internal/app"
	"kino/internal/domain"
	"kino/internal/store/sqlite"
	"kino/internal/transcode"
)

var embySegmentName = regexp.MustCompile(`^seg-([0-9]{5})\.ts$`)

func toTicks(milliseconds int64) int64 {
	if milliseconds <= 0 {
		return 0
	}
	if milliseconds > math.MaxInt64/10000 {
		return math.MaxInt64
	}
	return milliseconds * 10000
}

func (a API) playbackInfo(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	stream, err := a.playback.Stream(r.Context(), user, r.PathValue("itemID"))
	if err != nil {
		respondError(w, err)
		return
	}
	defer stream.File.Close()
	id := r.PathValue("itemID")
	session, err := domain.NewID()
	if err != nil {
		respondError(w, err)
		return
	}
	container := strings.ToLower(strings.TrimPrefix(filepath.Ext(stream.Info.Name()), "."))
	path := "/Videos/" + id + "/stream." + container + "?Static=true"
	source := map[string]any{
		"Id": r.PathValue("itemID"), "Protocol": "File", "Type": "Default",
		"Container": container, "Size": stream.Info.Size(),
		"SupportsDirectPlay": true, "SupportsDirectStream": true,
		"SupportsTranscoding": false, "IsRemote": false,
		"Path": path, "DirectStreamUrl": path, "MediaStreams": []any{},
	}
	if a.transcoder != nil && a.transcoder.Enabled() {
		if playbackSession, createErr := a.transcoder.CreateSession(r.Context(), user.ID, id, stream); createErr == nil {
			recommended, reason := transcode.Recommendation(playbackSession.Profile)
			source["SupportsDirectPlay"] = recommended == "direct"
			source["SupportsDirectStream"] = true
			source["SupportsTranscoding"] = true
			source["TranscodingSubProtocol"] = "hls"
			source["TranscodingUrl"] = "/api/v1/playback/" + playbackSession.ID + "/master.m3u8"
			source["TranscodeReasons"] = []string{reason}
		}
	}
	jsonResponse(w, map[string]any{
		"PlaySessionId": session,
		"MediaSources":  []map[string]any{source},
	})
}

func (a API) hlsMaster(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	session, ok := a.playbackSession(w, r, user)
	if !ok {
		return
	}
	serveHLSPlaylist(w, r, a.transcoder.MasterPlaylist(session))
}

func (a API) hlsVariant(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	session, ok := a.playbackSession(w, r, user)
	if !ok {
		return
	}
	playlist, err := a.transcoder.VariantPlaylist(session, r.PathValue("variant"))
	if err != nil {
		a.respondTranscodeError(w, err)
		return
	}
	serveHLSPlaylist(w, r, playlist)
}

func (a API) hlsSegment(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	session, ok := a.playbackSession(w, r, user)
	if !ok {
		return
	}
	match := embySegmentName.FindStringSubmatch(r.PathValue("segment"))
	if match == nil {
		a.respondTranscodeError(w, transcode.ErrNotFound)
		return
	}
	index, err := strconv.Atoi(match[1])
	if err != nil {
		a.respondTranscodeError(w, transcode.ErrNotFound)
		return
	}
	segment, err := a.transcoder.Segment(r.Context(), session, r.PathValue("variant"), index)
	if err != nil {
		a.respondTranscodeError(w, err)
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

func (a API) playbackSession(w http.ResponseWriter, r *http.Request, user sqlite.User) (*transcode.Session, bool) {
	if a.transcoder == nil {
		a.respondTranscodeError(w, transcode.ErrNotFound)
		return nil, false
	}
	session, ok := a.transcoder.Lookup(r.PathValue("sessionID"))
	if !ok || session.UserID != user.ID {
		a.respondTranscodeError(w, transcode.ErrNotFound)
		return nil, false
	}
	if _, err := a.playback.Item(r.Context(), user, session.ItemID); err != nil {
		a.respondTranscodeError(w, transcode.ErrNotFound)
		return nil, false
	}
	return session, true
}

func serveHLSPlaylist(w http.ResponseWriter, r *http.Request, body []byte) {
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

func (a API) respondTranscodeError(w http.ResponseWriter, err error) {
	status := http.StatusServiceUnavailable
	text := "could not prepare playback segment"
	switch {
	case errors.Is(err, transcode.ErrNotFound):
		status, text = http.StatusNotFound, http.StatusText(http.StatusNotFound)
	case errors.Is(err, transcode.ErrBusy):
		text = "transcoding capacity is temporarily busy"
	case errors.Is(err, transcode.ErrDisabled):
		text = "transcoding is disabled"
	}
	http.Error(w, text, status)
}

func (a API) stream(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	file, _, _ := strings.Cut(strings.ToLower(r.PathValue("file")), ".")
	if file != "stream" && file != "original" {
		respondError(w, sqlite.ErrNotFound)
		return
	}
	stream, err := a.playback.Stream(r.Context(), user, r.PathValue("itemID"))
	if err != nil {
		respondError(w, err)
		return
	}
	defer stream.File.Close()
	stream.ServeHTTP(w, r)
}

func (a API) playing(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	var body struct {
		ItemID string
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.ItemID == "" {
		http.Error(w, "ItemId is required", http.StatusBadRequest)
		return
	}
	if _, err := a.playback.Item(r.Context(), user, body.ItemID); err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a API) saveProgress(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	var body struct {
		ItemID             string
		PositionTicks      *int64
		RunTimeTicks       int64
		Played             bool
		PlayedToCompletion bool
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.ItemID == "" {
		body.ItemID = parameter(r.URL.Query(), "ItemId")
	}
	if body.ItemID == "" || body.PositionTicks == nil || *body.PositionTicks < 0 || body.RunTimeTicks < 0 || (body.RunTimeTicks > 0 && *body.PositionTicks > body.RunTimeTicks) {
		http.Error(w, "invalid playback progress", http.StatusBadRequest)
		return
	}
	duration := body.RunTimeTicks / 10000
	if duration == 0 {
		previous, err := a.progress.Get(r.Context(), user, body.ItemID)
		if err != nil {
			respondError(w, err)
			return
		}
		if previous.DurationMs >= *body.PositionTicks/10000 {
			duration = previous.DurationMs
		}
	}
	_, err := a.progress.Save(r.Context(), user, body.ItemID, app.ProgressUpdate{
		PositionMs: *body.PositionTicks / 10000, DurationMs: duration,
		Completed: body.Played || body.PlayedToCompletion,
	})
	if err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
