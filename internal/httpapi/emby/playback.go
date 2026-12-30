package emby

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	options, valid := parsePlaybackOptions(w, r)
	if !valid {
		return
	}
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
		"DefaultAudioStreamIndex": -1, "DefaultSubtitleStreamIndex": -1,
	}
	if a.transcoder != nil && a.transcoder.Enabled() {
		options.SkipKeyframeScan = true
		playbackSession, createErr := a.transcoder.CreateSessionWithOptions(r.Context(), user.ID, id, stream, options)
		if createErr != nil {
			if errors.Is(createErr, transcode.ErrInvalidTrack) {
				http.Error(w, "requested playback track is not available", http.StatusBadRequest)
				return
			}
		} else {
			recommended, reason := playbackSession.Recommendation()
			if playbackSession.SelectedSubtitleID != "" {
				recommended = "hls"
				if reason == "client_compatible" {
					reason = "subtitle"
				}
			}
			source["SupportsDirectPlay"] = recommended == "direct"
			source["SupportsDirectStream"] = recommended == "direct"
			source["SupportsTranscoding"] = true
			source["TranscodingSubProtocol"] = "hls"
			source["TranscodingUrl"] = "/api/v1/playback/" + playbackSession.ID + "/master.m3u8"
			source["TranscodeReasons"] = []string{reason}
			source["RunTimeTicks"] = toTicks(playbackSession.Profile.DurationMs)
			source["MediaStreams"] = embyMediaStreams(playbackSession)
			if playbackSession.SelectedAudioID != "" {
				if track, ok := selectedAudioTrack(playbackSession); ok {
					source["DefaultAudioStreamIndex"] = track.Index
				}
			}
			if playbackSession.SelectedSubtitleID != "" {
				if track, ok := selectedSubtitleTrack(playbackSession); ok {
					source["DefaultSubtitleStreamIndex"] = track.Index
				}
			}
		}
	} else if options.AudioTrackID != "" || options.SubtitleTrackID != "" ||
		options.SubtitleSpecified && !options.SubtitleDisabled ||
		options.AudioStreamIndex != nil || options.SubtitleStreamIndex != nil && *options.SubtitleStreamIndex != -1 {
		http.Error(w, "playback tracks require transcode discovery", http.StatusBadRequest)
		return
	}
	jsonResponse(w, map[string]any{
		"PlaySessionId": session,
		"MediaSources":  []map[string]any{source},
	})
}

type playbackSelectionPayload struct {
	AudioStreamIndex    *int `json:"AudioStreamIndex"`
	SubtitleStreamIndex *int `json:"SubtitleStreamIndex"`
}

func parsePlaybackOptions(w http.ResponseWriter, r *http.Request) (transcode.PlaybackOptions, bool) {
	var payload playbackSelectionPayload
	if r.Method == http.MethodPost {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		err := decoder.Decode(&payload)
		if err != nil && !errors.Is(err, io.EOF) {
			http.Error(w, "invalid JSON request", http.StatusBadRequest)
			return transcode.PlaybackOptions{}, false
		}
		if err == nil {
			var extra any
			if decoder.Decode(&extra) != io.EOF {
				http.Error(w, "invalid JSON request", http.StatusBadRequest)
				return transcode.PlaybackOptions{}, false
			}
		}
	}
	var options transcode.PlaybackOptions
	if raw, ok := queryValueInsensitive(r, "AudioStreamIndex"); ok {
		value, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			http.Error(w, "invalid audio stream index", http.StatusBadRequest)
			return transcode.PlaybackOptions{}, false
		}
		options.AudioStreamIndex = &value
	} else {
		options.AudioStreamIndex = payload.AudioStreamIndex
	}
	if raw, ok := queryValueInsensitive(r, "SubtitleStreamIndex"); ok {
		value, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			http.Error(w, "invalid subtitle stream index", http.StatusBadRequest)
			return transcode.PlaybackOptions{}, false
		}
		options.SubtitleStreamIndex = &value
	} else {
		options.SubtitleStreamIndex = payload.SubtitleStreamIndex
	}
	if options.SubtitleStreamIndex != nil && *options.SubtitleStreamIndex == -1 {
		options.SubtitleDisabled = true
	}
	return options, true
}

func queryValueInsensitive(r *http.Request, key string) (string, bool) {
	for name, values := range r.URL.Query() {
		if strings.EqualFold(name, key) && len(values) > 0 {
			return values[0], true
		}
	}
	return "", false
}

func embyMediaStreams(session *transcode.Session) []map[string]any {
	streams := make([]map[string]any, 0, 1+len(session.Profile.AudioTracks)+len(session.Profile.SubtitleTracks))
	if session.Profile.HasVideo {
		streams = append(streams, map[string]any{
			"Index": session.Profile.VideoStreamIndex, "Type": "Video",
			"Codec": session.Profile.VideoCodec, "IsDefault": true,
			"Width": session.Profile.Width, "Height": session.Profile.Height,
			"DisplayTitle": "Video",
		})
	}
	for index, track := range session.Profile.AudioTracks {
		title := track.Title
		if title == "" {
			if track.Language != "" {
				title = track.Language + " " + strings.ToUpper(track.Codec)
			} else {
				title = fmt.Sprintf("Audio %d", index+1)
			}
		}
		stream := map[string]any{
			"Index": track.Index, "Type": "Audio", "Codec": track.Codec,
			"Language": track.Language, "DisplayTitle": title,
			"Channels": track.Channels, "ChannelLayout": track.ChannelLayout,
			"IsDefault": track.IsDefault,
		}
		if track.Profile != "" {
			stream["Profile"] = track.Profile
		}
		streams = append(streams, stream)
	}
	for index, track := range session.Profile.SubtitleTracks {
		title := track.Title
		if title == "" {
			if track.Language != "" {
				title = track.Language
			} else {
				title = fmt.Sprintf("Subtitle %d", index+1)
			}
		}
		delivery := "Embed"
		if track.IsExternal {
			delivery = "External"
		}
		streams = append(streams, map[string]any{
			"Index": track.Index, "Type": "Subtitle", "Codec": track.Codec,
			"Language": track.Language, "DisplayTitle": title,
			"IsDefault": track.IsDefault, "IsForced": track.IsForced,
			"IsExternal": track.IsExternal, "IsTextSubtitleStream": true,
			"SupportsExternalStream": true, "DeliveryMethod": delivery,
		})
	}
	return streams
}

func selectedAudioTrack(session *transcode.Session) (transcode.AudioTrack, bool) {
	for _, track := range session.Profile.AudioTracks {
		if track.ID == session.SelectedAudioID {
			return track, true
		}
	}
	return transcode.AudioTrack{}, false
}

func selectedSubtitleTrack(session *transcode.Session) (transcode.SubtitleTrack, bool) {
	for _, track := range session.Profile.SubtitleTracks {
		if track.ID == session.SelectedSubtitleID {
			return track, true
		}
	}
	return transcode.SubtitleTrack{}, false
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

func (a API) playbackResource(w http.ResponseWriter, r *http.Request, user sqlite.User) {
	session, ok := a.playbackSession(w, r, user)
	if !ok {
		return
	}
	resource := strings.TrimPrefix(r.PathValue("resource"), "/")
	parts := strings.Split(resource, "/")
	for _, part := range parts {
		if part == "" {
			a.respondTranscodeError(w, transcode.ErrNotFound)
			return
		}
	}
	switch {
	case len(parts) == 1 && parts[0] == "master.m3u8":
		serveHLSPlaylist(w, r, a.transcoder.MasterPlaylist(session))
	case len(parts) == 2 && parts[1] == "index.m3u8":
		playlist, err := a.transcoder.VariantPlaylist(session, parts[0])
		if err != nil {
			a.respondTranscodeError(w, err)
			return
		}
		serveHLSPlaylist(w, r, playlist)
	case len(parts) == 2 && parts[0] == "subtitles" && strings.HasSuffix(parts[1], ".vtt"):
		subtitle, err := a.transcoder.SubtitleWebVTT(r.Context(), session, strings.TrimSuffix(parts[1], ".vtt"))
		if err != nil {
			a.respondTranscodeError(w, err)
			return
		}
		serveEmbyWebVTT(w, r, subtitle)
	case len(parts) == 2:
		match := embySegmentName.FindStringSubmatch(parts[1])
		if match == nil {
			a.respondTranscodeError(w, transcode.ErrNotFound)
			return
		}
		index, err := strconv.Atoi(match[1])
		if err != nil {
			a.respondTranscodeError(w, transcode.ErrNotFound)
			return
		}
		segment, err := a.transcoder.Segment(r.Context(), session, parts[0], index)
		if err != nil {
			a.respondTranscodeError(w, err)
			return
		}
		serveEmbyTS(w, r, segment)
	case len(parts) == 3 && parts[0] == "subtitles" && parts[2] == "index.m3u8":
		playlist, err := a.transcoder.SubtitlePlaylist(session, parts[1])
		if err != nil {
			a.respondTranscodeError(w, err)
			return
		}
		serveHLSPlaylist(w, r, playlist)
	case len(parts) == 3 && parts[0] == "subtitles" && parts[2] == "00000.vtt":
		subtitle, err := a.transcoder.SubtitleSegment(r.Context(), session, parts[1])
		if err != nil {
			a.respondTranscodeError(w, err)
			return
		}
		serveEmbyWebVTT(w, r, subtitle)
	default:
		a.respondTranscodeError(w, transcode.ErrNotFound)
	}
}

func serveEmbyTS(w http.ResponseWriter, r *http.Request, segment []byte) {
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

func serveEmbyWebVTT(w http.ResponseWriter, r *http.Request, body []byte) {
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

func (a API) respondTranscodeError(w http.ResponseWriter, err error) {
	status := http.StatusServiceUnavailable
	text := "could not prepare playback segment"
	switch {
	case errors.Is(err, transcode.ErrNotFound):
		status, text = http.StatusNotFound, http.StatusText(http.StatusNotFound)
	case errors.Is(err, transcode.ErrInvalidTrack):
		status, text = http.StatusBadRequest, "requested playback track is not available"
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
