package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino/internal/app"
	"kino/internal/store/sqlite"
	"kino/internal/transcode"
)

func TestPlaybackDecisionDisabledAndProbeFailure(t *testing.T) {
	s, id, _ := streamFixture(t)
	disabled := transcode.NewManager(transcode.Config{Mode: "disabled"})
	handler := RequestID(NewRouterWithTranscoder(s.store.DB, s.sessions, disabled))
	response := getJSON(t, handler, "/api/v1/items/"+id+"/playback", s.admin)
	if response.Code != http.StatusOK {
		t.Fatalf("disabled playback=%d %s", response.Code, response.Body.String())
	}
	var decision struct {
		Recommended string `json:"recommended"`
		Reason      string `json:"reason"`
		Direct      struct {
			Available bool   `json:"available"`
			URL       string `json:"url"`
		} `json:"direct"`
		HLS struct {
			Available bool `json:"available"`
		} `json:"hls"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decision); err != nil {
		t.Fatal(err)
	}
	if decision.Recommended != "direct" || decision.Reason != "transcoding_disabled" ||
		!decision.Direct.Available || decision.HLS.Available {
		t.Fatalf("disabled decision=%+v", decision)
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	probeFail := transcode.NewManager(transcode.Config{
		Mode: "software", Hardware: "none", FFmpeg: mustPath(t, "ffmpeg"),
		FFprobe: mustPath(t, "ffprobe"), SegmentSeconds: 6,
	})
	handler = RequestID(NewRouterWithTranscoder(s.store.DB, s.sessions, probeFail))
	response = getJSON(t, handler, "/api/v1/items/"+id+"/playback", s.admin)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"reason":"transcode_unavailable"`) {
		t.Fatalf("probe failure=%d %s", response.Code, response.Body.String())
	}
}

func TestPlaybackHLSAndAuthorization(t *testing.T) {
	requireMediaTools(t)
	s := newCatalogTestServer(t)
	library, err := sqlite.GetLibrary(context.Background(), s.store.DB, s.libraryID)
	if err != nil {
		t.Fatal(err)
	}
	var id, relative string
	if err := s.store.DB.QueryRow(`
		SELECT i.id,f.relative_path
		FROM media_items i JOIN media_files f ON f.media_item_id=i.id
		WHERE i.kind='movie' ORDER BY i.id LIMIT 1`).Scan(&id, &relative); err != nil {
		t.Fatal(err)
	}
	generateHEVCSample(t, filepath.Join(library.RootPath, relative))
	manager := transcode.NewManager(transcode.Config{
		Mode: "software", Hardware: "none", FFmpeg: mustPath(t, "ffmpeg"),
		FFprobe: mustPath(t, "ffprobe"), MaxConcurrency: 2,
		SegmentSeconds: 6, SessionTTL: time.Hour,
	})
	handler := RequestID(NewRouterWithTranscoder(s.store.DB, s.sessions, manager))

	response := getJSON(t, handler, "/api/v1/items/"+id+"/playback", s.admin)
	if response.Code != http.StatusOK {
		t.Fatalf("playback=%d %s", response.Code, response.Body.String())
	}
	var decision struct {
		Recommended string `json:"recommended"`
		HLS         struct {
			Available bool   `json:"available"`
			URL       string `json:"url"`
			Variants  []struct {
				ID     string `json:"id"`
				Height int    `json:"height"`
			} `json:"variants"`
		} `json:"hls"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decision); err != nil {
		t.Fatal(err)
	}
	if decision.Recommended != "hls" || !decision.HLS.Available || decision.HLS.URL == "" || len(decision.HLS.Variants) < 2 {
		t.Fatalf("decision=%+v", decision)
	}
	master := getJSON(t, handler, decision.HLS.URL, s.admin)
	if master.Code != http.StatusOK || master.Header().Get("Content-Type") != "application/vnd.apple.mpegurl" ||
		!strings.Contains(master.Body.String(), "#EXT-X-STREAM-INF") || !strings.Contains(master.Body.String(), "#EXT-X-INDEPENDENT-SEGMENTS") {
		t.Fatalf("master=%d %v %s", master.Code, master.Header(), master.Body.String())
	}
	head := streamRequest(handler, http.MethodHead, decision.HLS.URL, "", s.admin, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
		t.Fatalf("master HEAD=%d headers=%v body=%q", head.Code, head.Header(), head.Body.String())
	}
	variant := decision.HLS.Variants[1].ID
	playlistPath := strings.TrimSuffix(decision.HLS.URL, "/master.m3u8") + "/" + variant + "/index.m3u8"
	playlist := getJSON(t, handler, playlistPath, s.admin)
	if playlist.Code != http.StatusOK || !strings.Contains(playlist.Body.String(), "seg-00000.ts") ||
		!strings.Contains(playlist.Body.String(), "#EXT-X-ENDLIST") {
		t.Fatalf("variant playlist=%d %s", playlist.Code, playlist.Body.String())
	}
	segmentPath := strings.TrimSuffix(playlistPath, "/index.m3u8") + "/seg-00000.ts"
	segment := getJSON(t, handler, segmentPath, s.admin)
	if segment.Code != http.StatusOK || segment.Header().Get("Content-Type") != "video/mp2t" ||
		segment.Body.Len() == 0 || segment.Body.Bytes()[0] != 0x47 {
		t.Fatalf("segment=%d headers=%v bytes=%d", segment.Code, segment.Header(), segment.Body.Len())
	}

	if response := getJSON(t, handler, decision.HLS.URL, nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous master=%d", response.Code)
	}
	other := s.viewer(t, "hls-other", true)
	if response := getJSON(t, handler, decision.HLS.URL, other); response.Code != http.StatusNotFound {
		t.Fatalf("cross-user master=%d", response.Code)
	}
	if response := getJSON(t, handler, strings.TrimSuffix(decision.HLS.URL, "/master.m3u8")+"/missing/index.m3u8", s.admin); response.Code != http.StatusNotFound {
		t.Fatalf("missing variant=%d", response.Code)
	}
	if response := getJSON(t, handler, strings.TrimSuffix(playlistPath, "/index.m3u8")+"/seg-99999.ts", s.admin); response.Code != http.StatusNotFound {
		t.Fatalf("out-of-range segment=%d", response.Code)
	}

	// An Emby token is accepted on the same v1 playback routes.
	_, token, err := (app.EmbySessions{DB: s.store.DB}).Login(context.Background(), "admin", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	embyMaster := streamRequest(handler, http.MethodGet, decision.HLS.URL+"?api_key="+token, "", nil, nil)
	if embyMaster.Code != http.StatusOK {
		t.Fatalf("v1 Emby token master=%d %s", embyMaster.Code, embyMaster.Body.String())
	}

	// A granted viewer can play, and revoking the grant invalidates existing HLS URLs.
	viewer := s.viewer(t, "hls-viewer", true)
	viewerDecision := getJSON(t, handler, "/api/v1/items/"+id+"/playback", viewer)
	var viewerPlayback struct {
		HLS struct {
			URL string `json:"url"`
		} `json:"hls"`
	}
	if viewerDecision.Code != http.StatusOK || json.Unmarshal(viewerDecision.Body.Bytes(), &viewerPlayback) != nil || viewerPlayback.HLS.URL == "" {
		t.Fatalf("viewer playback=%d %s", viewerDecision.Code, viewerDecision.Body.String())
	}
	if response := getJSON(t, handler, viewerPlayback.HLS.URL, viewer); response.Code != http.StatusOK {
		t.Fatalf("viewer master=%d", response.Code)
	}
	if _, err := s.store.DB.Exec("DELETE FROM user_library_grants"); err != nil {
		t.Fatal(err)
	}
	if response := getJSON(t, handler, viewerPlayback.HLS.URL, viewer); response.Code != http.StatusNotFound {
		t.Fatalf("revoked master=%d", response.Code)
	}

	// Explicit stop releases a session immediately.
	parts := strings.Split(strings.Trim(decision.HLS.URL, "/"), "/")
	sessionPath := "/" + strings.Join(parts[:len(parts)-1], "/")
	csrfStatus := getJSON(t, handler, "/api/v1/setup/status", s.admin)
	var csrf *http.Cookie
	for _, cookie := range csrfStatus.Result().Cookies() {
		if cookie.Name == "kino_csrf" {
			csrf = cookie
		}
	}
	if csrf == nil {
		t.Fatal("missing CSRF cookie")
	}
	stopRequest := httptest.NewRequest(http.MethodDelete, sessionPath, nil)
	stopRequest.AddCookie(s.admin)
	stopRequest.AddCookie(csrf)
	stopRequest.Header.Set("X-CSRF-Token", csrf.Value)
	stopResponse := httptest.NewRecorder()
	handler.ServeHTTP(stopResponse, stopRequest)
	if stopResponse.Code != http.StatusNoContent {
		t.Fatalf("stop=%d %s", stopResponse.Code, stopResponse.Body.String())
	}
	if response := getJSON(t, handler, decision.HLS.URL, s.admin); response.Code != http.StatusNotFound {
		t.Fatalf("stopped session master=%d", response.Code)
	}
}

func TestPlaybackAudioAndSubtitleSelectionRoutes(t *testing.T) {
	requireMediaTools(t)
	s := newCatalogTestServer(t)
	library, err := sqlite.GetLibrary(context.Background(), s.store.DB, s.libraryID)
	if err != nil {
		t.Fatal(err)
	}
	var id, relative string
	if err := s.store.DB.QueryRow(`
		SELECT i.id,f.relative_path
		FROM media_items i JOIN media_files f ON f.media_item_id=i.id
		WHERE i.kind='movie' ORDER BY i.id LIMIT 1`).Scan(&id, &relative); err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(library.RootPath, relative)
	externalPath := strings.TrimSuffix(mediaPath, filepath.Ext(mediaPath)) + ".zh.srt"
	generateTrackedSample(t, mediaPath, externalPath)
	manager := transcode.NewManager(transcode.Config{
		Mode: "software", Hardware: "none", FFmpeg: mustPath(t, "ffmpeg"),
		FFprobe: mustPath(t, "ffprobe"), MaxConcurrency: 2,
		SegmentSeconds: 6, SessionTTL: time.Hour,
	})
	handler := RequestID(NewRouterWithTranscoder(s.store.DB, s.sessions, manager))

	response := getJSON(t, handler,
		"/api/v1/items/"+id+"/playback?audio=audio-1&subtitle=subtitle-1", s.admin)
	if response.Code != http.StatusOK {
		t.Fatalf("selected playback=%d %s", response.Code, response.Body.String())
	}
	var decision struct {
		Recommended      string `json:"recommended"`
		Reason           string `json:"reason"`
		SelectedAudio    string `json:"selectedAudio"`
		SelectedSubtitle string `json:"selectedSubtitle"`
		AudioTracks      []struct {
			ID          string `json:"id"`
			StreamIndex int    `json:"streamIndex"`
			Language    string `json:"language"`
			IsDefault   bool   `json:"isDefault"`
		} `json:"audioTracks"`
		SubtitleTracks []struct {
			ID          string `json:"id"`
			StreamIndex int    `json:"streamIndex"`
			Kind        string `json:"kind"`
			Language    string `json:"language"`
			IsExternal  bool   `json:"isExternal"`
		} `json:"subtitleTracks"`
		HLS struct {
			URL string `json:"url"`
		} `json:"hls"`
		Subtitles struct {
			Available bool   `json:"available"`
			URL       string `json:"url"`
			HLSURL    string `json:"hlsUrl"`
		} `json:"subtitles"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decision); err != nil {
		t.Fatal(err)
	}
	if decision.Recommended != "hls" || decision.Reason != "audio_track" ||
		decision.SelectedAudio != "audio-1" || decision.SelectedSubtitle != "subtitle-1" ||
		len(decision.AudioTracks) != 2 || len(decision.SubtitleTracks) != 2 ||
		decision.AudioTracks[1].StreamIndex <= decision.AudioTracks[0].StreamIndex ||
		decision.SubtitleTracks[1].StreamIndex <= 0 ||
		decision.SubtitleTracks[1].Kind != "external" ||
		!decision.SubtitleTracks[1].IsExternal || !decision.Subtitles.Available {
		t.Fatalf("decision=%+v", decision)
	}
	master := getJSON(t, handler, decision.HLS.URL, s.admin)
	if master.Code != http.StatusOK ||
		!strings.Contains(master.Body.String(), "#EXT-X-MEDIA:TYPE=SUBTITLES") ||
		!strings.Contains(master.Body.String(), `SUBTITLES="subs"`) ||
		!strings.Contains(master.Body.String(), "subtitles/subtitle-1/index.m3u8") {
		t.Fatalf("master=%d %s", master.Code, master.Body.String())
	}
	playlist := getJSON(t, handler, decision.Subtitles.HLSURL, s.admin)
	if playlist.Code != http.StatusOK || !strings.Contains(playlist.Body.String(), "00000.vtt") {
		t.Fatalf("subtitle playlist=%d %s", playlist.Code, playlist.Body.String())
	}
	segment := getJSON(t, handler, strings.TrimSuffix(decision.Subtitles.HLSURL, "/index.m3u8")+"/00000.vtt", s.admin)
	if segment.Code != http.StatusOK ||
		segment.Header().Get("Content-Type") != "text/vtt; charset=utf-8" ||
		!strings.Contains(segment.Body.String(), "WEBVTT") ||
		!strings.Contains(segment.Body.String(), "X-TIMESTAMP-MAP=") ||
		!strings.Contains(segment.Body.String(), "External subtitle") {
		t.Fatalf("subtitle segment=%d headers=%v body=%q", segment.Code, segment.Header(), segment.Body.String())
	}
	directSubtitle := getJSON(t, handler, decision.Subtitles.URL, s.admin)
	if directSubtitle.Code != http.StatusOK || !strings.Contains(directSubtitle.Body.String(), "External subtitle") {
		t.Fatalf("direct subtitle=%d %s", directSubtitle.Code, directSubtitle.Body.String())
	}
	if anonymous := getJSON(t, handler, decision.Subtitles.URL, nil); anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous subtitle=%d", anonymous.Code)
	}
	other := s.viewer(t, "subtitle-other", true)
	if crossUser := getJSON(t, handler, decision.Subtitles.URL, other); crossUser.Code != http.StatusNotFound {
		t.Fatalf("cross-user subtitle=%d", crossUser.Code)
	}
	for _, path := range []string{
		"/api/v1/items/" + id + "/playback?audio=audio-9",
		"/api/v1/items/" + id + "/playback?subtitle=subtitle-9",
		"/api/v1/items/" + id + "/playback?subtitle=",
	} {
		if invalid := getJSON(t, handler, path, s.admin); invalid.Code != http.StatusBadRequest {
			t.Fatalf("invalid selection %s=%d %s", path, invalid.Code, invalid.Body.String())
		}
	}

	viewer := s.viewer(t, "subtitle-viewer", true)
	viewerDecisionResponse := getJSON(t, handler,
		"/api/v1/items/"+id+"/playback?subtitle=subtitle-1", viewer)
	if viewerDecisionResponse.Code != http.StatusOK {
		t.Fatalf("viewer playback=%d %s", viewerDecisionResponse.Code, viewerDecisionResponse.Body.String())
	}
	var viewerDecision struct {
		Subtitles struct {
			URL string `json:"url"`
		} `json:"subtitles"`
	}
	if err := json.Unmarshal(viewerDecisionResponse.Body.Bytes(), &viewerDecision); err != nil || viewerDecision.Subtitles.URL == "" {
		t.Fatalf("viewer decision=%s err=%v", viewerDecisionResponse.Body.String(), err)
	}
	if allowed := getJSON(t, handler, viewerDecision.Subtitles.URL, viewer); allowed.Code != http.StatusOK {
		t.Fatalf("viewer subtitle=%d %s", allowed.Code, allowed.Body.String())
	}
	if _, err := s.store.DB.Exec("DELETE FROM user_library_grants WHERE user_id=?",
		mustUserID(t, s, "subtitle-viewer")); err != nil {
		t.Fatal(err)
	}
	if revoked := getJSON(t, handler, viewerDecision.Subtitles.URL, viewer); revoked.Code != http.StatusNotFound {
		t.Fatalf("revoked subtitle=%d %s", revoked.Code, revoked.Body.String())
	}
}

func requireMediaTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
}

func mustPath(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func generateHEVCSample(t *testing.T, path string) {
	t.Helper()
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=24",
		"-f", "lavfi", "-i", "sine=sample_rate=48000",
		"-t", "8", "-c:v", "libx265", "-preset", "ultrafast",
		"-pix_fmt", "yuv420p", "-c:a", "eac3", path,
	}
	if output, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("generate HEVC sample: %v: %s", err, output)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func generateTrackedSample(t *testing.T, mediaPath, externalPath string) {
	t.Helper()
	embeddedPath := filepath.Join(t.TempDir(), "embedded.srt")
	if err := os.WriteFile(embeddedPath, []byte(
		"1\n00:00:00,000 --> 00:00:02,500\nEmbedded subtitle\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(externalPath, []byte(
		"1\n00:00:00,000 --> 00:00:02,500\nExternal subtitle\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=24",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=44100",
		"-i", embeddedPath,
		"-map", "0:v:0", "-map", "1:a:0", "-map", "2:a:0", "-map", "3:s:0",
		"-t", "6", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "128k",
		"-metadata:s:a:0", "language=zho", "-disposition:a:0", "default",
		"-metadata:s:a:1", "language=eng", "-disposition:a:1", "0",
		"-c:s", "subrip", "-metadata:s:s:0", "language=eng", "-disposition:s:0", "default",
		mediaPath,
	}
	if output, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("generate tracked sample: %v: %s", err, output)
	}
}

func mustUserID(t *testing.T, s *catalogTestServer, name string) string {
	t.Helper()
	var id string
	if err := s.store.DB.QueryRow("SELECT id FROM users WHERE name=?", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
