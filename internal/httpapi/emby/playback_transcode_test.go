package emby

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino/internal/auth"
	"kino/internal/autosync"
	"kino/internal/httpapi/v1"
	"kino/internal/media"
	"kino/internal/scanner"
	"kino/internal/store/sqlite"
	"kino/internal/transcode"
	"kino/migrations"
)

func TestPlaybackInfoAdvertisesAndServesHLS(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	ctx := context.Background()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := sqlite.Migrate(ctx, store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	library, err := sqlite.CreateLibrary(ctx, store.DB, "Movies", "movies", root)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("test-only-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := sqlite.CreateUserWithGrants(ctx, store.DB, "viewer", hash, "viewer", []string{library.ID})
	if err != nil {
		t.Fatal(err)
	}
	other, err := sqlite.CreateUserWithGrants(ctx, store.DB, "other", hash, "viewer", []string{library.ID})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sample.mkv")
	generateEmbyHEVC(t, path)
	if _, err := sqlite.ReplaceCatalog(ctx, store.DB, library.ID, "scan", []scanner.Discovered{{
		Kind: "movie", Title: "Sample", RelativePath: "sample.mkv",
		ContentType: "video/x-matroska", ModifiedAt: time.Now(),
	}}); err != nil {
		t.Fatal(err)
	}
	var itemID string
	if err := store.DB.QueryRow("SELECT id FROM media_items WHERE kind='movie'").Scan(&itemID); err != nil {
		t.Fatal(err)
	}
	manager := transcode.NewManager(transcode.Config{
		Mode: "software", Hardware: "none", FFmpeg: mustToolPath(t, "ffmpeg"),
		FFprobe: mustToolPath(t, "ffprobe"), MaxConcurrency: 2,
		SegmentSeconds: 3, SessionTTL: time.Hour,
	})
	mux := http.NewServeMux()
	if err := RegisterWithTranscoder(ctx, mux, store.DB, manager); err != nil {
		t.Fatal(err)
	}
	sessions, err := auth.NewSessionManager([]byte(strings.Repeat("e", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/api/", v1.NewRouterWithTranscoder(store.DB, sessions, manager))

	login := func(name string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/emby/Users/AuthenticateByName", strings.NewReader(
			`{"Username":"`+name+`","Pw":"test-only-password"}`,
		))
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("login %s=%d %s", name, res.Code, res.Body.String())
		}
		var result struct{ AccessToken string }
		if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.AccessToken
	}
	request := func(method, path, token string, headers map[string]string, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("X-Emby-Authorization", `MediaBrowser Client="SenPlayer", Token="`+token+`"`)
		}
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		return res
	}
	token := login("viewer")
	otherToken := login("other")
	lastTranscodingURL := ""
	for _, prefix := range []string{"", "/emby"} {
		res := request(http.MethodPost, prefix+"/Items/"+itemID+"/PlaybackInfo", token, nil, "{}")
		if res.Code != http.StatusOK {
			t.Fatalf("PlaybackInfo %s=%d %s", prefix, res.Code, res.Body.String())
		}
		var info struct {
			MediaSources []struct {
				SupportsDirectPlay  bool   `json:"SupportsDirectPlay"`
				SupportsTranscoding bool   `json:"SupportsTranscoding"`
				TranscodingUrl      string `json:"TranscodingUrl"`
				DirectStreamUrl     string `json:"DirectStreamUrl"`
			} `json:"MediaSources"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		if len(info.MediaSources) != 1 || info.MediaSources[0].SupportsDirectPlay ||
			!info.MediaSources[0].SupportsTranscoding ||
			!strings.HasPrefix(info.MediaSources[0].TranscodingUrl, "/api/v1/playback/") ||
			strings.Contains(info.MediaSources[0].TranscodingUrl, token) ||
			strings.Contains(info.MediaSources[0].TranscodingUrl, root) {
			t.Fatalf("PlaybackInfo %s=%+v", prefix, info)
		}
		direct := request(http.MethodGet, prefix+info.MediaSources[0].DirectStreamUrl, token,
			map[string]string{"Range": "bytes=0-63"}, "")
		if direct.Code != http.StatusPartialContent || direct.Body.Len() != 64 {
			t.Fatalf("direct stream %s=%d body=%d", prefix, direct.Code, direct.Body.Len())
		}
		transcodingURL := info.MediaSources[0].TranscodingUrl
		lastTranscodingURL = transcodingURL
		masterPath := transcodingURL
		if prefix == "/emby" {
			masterPath = prefix + transcodingURL
		}
		master := request(http.MethodGet, masterPath, token, nil, "")
		if master.Code != http.StatusOK || !strings.Contains(master.Body.String(), "#EXT-X-STREAM-INF") {
			t.Fatalf("master %s=%d %s", masterPath, master.Code, master.Body.String())
		}
		if masterPath == prefix+transcodingURL && prefix == "/emby" {
			double := request(http.MethodGet, "/emby/emby"+transcodingURL, token, nil, "")
			if double.Code != http.StatusOK {
				t.Fatalf("double-prefix master=%d %s", double.Code, double.Body.String())
			}
		}
		if anonymous := request(http.MethodGet, masterPath, "", nil, ""); anonymous.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous master=%d", anonymous.Code)
		}
		if crossUser := request(http.MethodGet, masterPath, otherToken, nil, ""); crossUser.Code != http.StatusNotFound {
			t.Fatalf("cross-user master=%d", crossUser.Code)
		}
		lines := strings.Split(strings.TrimSpace(master.Body.String()), "\n")
		variant := ""
		for _, line := range lines {
			if !strings.HasPrefix(line, "#") && strings.HasSuffix(line, "/index.m3u8") {
				variant = strings.TrimSuffix(line, "/index.m3u8")
				break
			}
		}
		if variant == "" {
			t.Fatalf("no variant in master: %s", master.Body.String())
		}
		playlistPath := strings.TrimSuffix(masterPath, "/master.m3u8") + "/" + variant + "/index.m3u8"
		playlist := request(http.MethodGet, playlistPath, token, nil, "")
		if playlist.Code != http.StatusOK || !strings.Contains(playlist.Body.String(), "seg-00000.ts") {
			t.Fatalf("variant playlist=%d %s", playlist.Code, playlist.Body.String())
		}
		var segments [][]byte
		fetch := func(index int) {
			t.Helper()
			name := fmt.Sprintf("seg-%05d.ts", index)
			if !strings.Contains(playlist.Body.String(), name) {
				t.Fatalf("missing %s in playlist: %s", name, playlist.Body.String())
			}
			path := strings.TrimSuffix(playlistPath, "index.m3u8") + name
			segment := request(http.MethodGet, path, token, nil, "")
			data := segment.Body.Bytes()
			if segment.Code != http.StatusOK || segment.Header().Get("Content-Type") != "video/mp2t" ||
				len(data) == 0 || len(data)%188 != 0 || data[0] != 0x47 {
				t.Fatalf("%s status=%d headers=%v bytes=%d", name, segment.Code, segment.Header(), len(data))
			}
			probe := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-count_packets",
				"-show_entries", "stream=nb_read_packets", "-of", "csv=p=0", "-i", "pipe:0")
			probe.Stdin = bytes.NewReader(data)
			output, err := probe.Output()
			if err != nil || strings.TrimSpace(string(output)) == "" || strings.Contains(string(output), "N/A") {
				t.Fatalf("%s video packets=%q: %v", name, output, err)
			}
			for _, earlier := range segments {
				if bytes.Equal(earlier, data) {
					t.Fatalf("%s repeated an earlier segment", name)
				}
			}
			segments = append(segments, data)
		}
		fetch(0)
		dir := t.TempDir()
		t.Setenv("KINO_SYNC_DIR", dir)
		checkPlaybackDuringSync(t, dir, fetch)
		fetch(2)
	}
	if _, err := store.DB.Exec("DELETE FROM user_library_grants WHERE user_id=?", user.ID); err != nil {
		t.Fatal(err)
	}
	res := request(http.MethodGet, lastTranscodingURL, token, nil, "")
	if res.Code != http.StatusNotFound {
		t.Fatalf("revoked HLS=%d %s", res.Code, res.Body.String())
	}
	_ = other
}

func checkPlaybackDuringSync(t *testing.T, dir string, fetch func(int)) {
	t.Helper()
	before := media.CacheVersion()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	blocked := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	var watchErr error
	go func() {
		defer close(done)
		watchErr = autosync.Watch(ctx, dir, time.Hour, func(stage, previous string) error {
			defer cancel()
			close(blocked)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return os.Mkdir(stage, 0700)
			}
		})
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case <-blocked:
	case <-done:
		t.Fatalf("sync stopped before reaching upstream: %v", watchErr)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	running, err := autosync.Read(dir)
	if err != nil || running.State != "running" || media.CacheVersion() != before {
		t.Fatalf("blocked sync status=%+v err=%v", running, err)
	}
	fetch(1)
	if media.CacheVersion() != before {
		t.Fatal("cache changed during blocked segment request")
	}
	close(release)
	<-done
	published, err := autosync.Read(dir)
	if watchErr != nil || err != nil || published.State != "success" || published.Version == "" ||
		published.Version == running.Version || media.CacheVersion() == before {
		t.Fatalf("cache publication status=%+v read=%v watch=%v", published, err, watchErr)
	}
}

func TestPlaybackInfoAudioSubtitleSelectionAndRoutes(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	ctx := context.Background()
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := sqlite.Migrate(ctx, store.DB, migrations.FS); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	library, err := sqlite.CreateLibrary(ctx, store.DB, "Movies", "movies", root)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("test-only-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := sqlite.CreateUserWithGrants(ctx, store.DB, "tracks-viewer", hash, "viewer", []string{library.ID})
	if err != nil {
		t.Fatal(err)
	}
	other, err := sqlite.CreateUserWithGrants(ctx, store.DB, "tracks-other", hash, "viewer", []string{library.ID})
	if err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(root, "tracked.mkv")
	generateEmbyTrackedSample(t, mediaPath)
	probeLog := filepath.Join(t.TempDir(), "probe.log")
	probe := filepath.Join(t.TempDir(), "ffprobe")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\nexec %q \"$@\"\n", probeLog, mustToolPath(t, "ffprobe"))
	if err := os.WriteFile(probe, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.ReplaceCatalog(ctx, store.DB, library.ID, "scan", []scanner.Discovered{{
		Kind: "movie", Title: "Tracked", RelativePath: "tracked.mkv",
		ContentType: "video/x-matroska", ModifiedAt: time.Now(),
	}}); err != nil {
		t.Fatal(err)
	}
	var itemID string
	if err := store.DB.QueryRow("SELECT id FROM media_items WHERE kind='movie'").Scan(&itemID); err != nil {
		t.Fatal(err)
	}
	manager := transcode.NewManager(transcode.Config{
		Mode: "software", Hardware: "none", FFmpeg: mustToolPath(t, "ffmpeg"),
		FFprobe: probe, MaxConcurrency: 2,
		SegmentSeconds: 4, SessionTTL: time.Hour,
	})
	mux := http.NewServeMux()
	if err := RegisterWithTranscoder(ctx, mux, store.DB, manager); err != nil {
		t.Fatal(err)
	}
	sessions, err := auth.NewSessionManager([]byte(strings.Repeat("t", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/api/", v1.NewRouterWithTranscoder(store.DB, sessions, manager))
	login := func(name string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/emby/Users/AuthenticateByName", strings.NewReader(
			`{"Username":"`+name+`","Pw":"test-only-password"}`,
		))
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("login %s=%d %s", name, res.Code, res.Body.String())
		}
		var result struct{ AccessToken string }
		if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.AccessToken
	}
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("X-Emby-Authorization", `MediaBrowser Client="SenPlayer", Token="`+token+`"`)
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		return res
	}
	token := login("tracks-viewer")
	otherToken := login("tracks-other")

	type mediaSource struct {
		RunTimeTicks               int64
		SupportsDirectPlay         bool   `json:"SupportsDirectPlay"`
		SupportsDirectStream       bool   `json:"SupportsDirectStream"`
		TranscodingUrl             string `json:"TranscodingUrl"`
		DefaultAudioStreamIndex    int    `json:"DefaultAudioStreamIndex"`
		DefaultSubtitleStreamIndex int    `json:"DefaultSubtitleStreamIndex"`
		MediaStreams               []struct {
			Index                int    `json:"Index"`
			Type                 string `json:"Type"`
			Codec                string `json:"Codec"`
			Language             string `json:"Language"`
			IsExternal           bool   `json:"IsExternal"`
			IsTextSubtitleStream bool   `json:"IsTextSubtitleStream"`
		} `json:"MediaStreams"`
	}
	var lastSubtitleURL, lastSubtitleSegmentURL string
	cases := []struct {
		prefix, method, path, body string
	}{
		{"", http.MethodPost, "/Items/" + itemID + "/PlaybackInfo",
			`{"AudioStreamIndex":2,"SubtitleStreamIndex":4}`},
		{"/emby", http.MethodGet, "/emby/Items/" + itemID + "/PlaybackInfo?AudioStreamIndex=2&SubtitleStreamIndex=4", ""},
	}
	for _, tc := range cases {
		res := request(tc.method, tc.path, token, tc.body)
		if res.Code != http.StatusOK {
			t.Fatalf("PlaybackInfo %s=%d %s", tc.path, res.Code, res.Body.String())
		}
		var info struct {
			MediaSources []mediaSource `json:"MediaSources"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		if len(info.MediaSources) != 1 {
			t.Fatalf("sources=%+v", info)
		}
		source := info.MediaSources[0]
		sessionID := strings.TrimSuffix(strings.TrimPrefix(source.TranscodingUrl, "/api/v1/playback/"), "/master.m3u8")
		session, ok := manager.Lookup(sessionID)
		if !ok || source.RunTimeTicks <= 0 || source.RunTimeTicks != session.Profile.DurationMs*10000 {
			t.Fatalf("invalid media source duration: %d", source.RunTimeTicks)
		}
		for _, variant := range session.Variants {
			if variant.VideoCopy {
				t.Fatal("unchecked keyframes must disable video copy")
			}
		}
		if source.SupportsDirectPlay || source.SupportsDirectStream ||
			source.DefaultAudioStreamIndex != 2 ||
			source.DefaultSubtitleStreamIndex != 4 || len(source.MediaStreams) != 5 {
			t.Fatalf("selected source=%+v", source)
		}
		var externalText bool
		for _, stream := range source.MediaStreams {
			if stream.Type == "Subtitle" && stream.Index == 4 {
				externalText = stream.IsExternal && stream.IsTextSubtitleStream &&
					stream.Codec == "subrip" && stream.Language == "zh"
			}
		}
		if !externalText {
			t.Fatalf("external subtitle metadata missing: %+v", source.MediaStreams)
		}
		masterPath := source.TranscodingUrl
		if tc.prefix != "" {
			masterPath = tc.prefix + masterPath
		}
		master := request(http.MethodGet, masterPath, token, "")
		if master.Code != http.StatusOK ||
			!strings.Contains(master.Body.String(), "#EXT-X-MEDIA:TYPE=SUBTITLES") ||
			!strings.Contains(master.Body.String(), `SUBTITLES="subs"`) {
			t.Fatalf("master %s=%d %s", masterPath, master.Code, master.Body.String())
		}
		base := strings.TrimSuffix(masterPath, "/master.m3u8")
		lastSubtitleURL = base + "/subtitles/subtitle-1/index.m3u8"
		playlist := request(http.MethodGet, lastSubtitleURL, token, "")
		if playlist.Code != http.StatusOK || !strings.Contains(playlist.Body.String(), "00000.vtt") {
			t.Fatalf("subtitle playlist=%d %s", playlist.Code, playlist.Body.String())
		}
		lastSubtitleSegmentURL = base + "/subtitles/subtitle-1/00000.vtt"
		segment := request(http.MethodGet, lastSubtitleSegmentURL, token, "")
		if segment.Code != http.StatusOK ||
			segment.Header().Get("Content-Type") != "text/vtt; charset=utf-8" ||
			!strings.Contains(segment.Body.String(), "X-TIMESTAMP-MAP=") ||
			!strings.Contains(segment.Body.String(), "External subtitle") {
			t.Fatalf("subtitle segment=%d %v %s", segment.Code, segment.Header(), segment.Body.String())
		}
		if tc.prefix == "/emby" {
			legacy := request(http.MethodGet, "/emby"+masterPath, token, "")
			if legacy.Code != http.StatusOK {
				t.Fatalf("double-prefix master=%d %s", legacy.Code, legacy.Body.String())
			}
			legacySubtitle := request(http.MethodGet, "/emby"+lastSubtitleURL, token, "")
			if legacySubtitle.Code != http.StatusOK {
				t.Fatalf("double-prefix subtitle=%d %s", legacySubtitle.Code, legacySubtitle.Body.String())
			}
		}
	}

	if anonymous := request(http.MethodGet, lastSubtitleSegmentURL, "", ""); anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous subtitle=%d", anonymous.Code)
	}
	if crossUser := request(http.MethodGet, lastSubtitleSegmentURL, otherToken, ""); crossUser.Code != http.StatusNotFound {
		t.Fatalf("cross-user subtitle=%d", crossUser.Code)
	}

	disabledResponse := request(http.MethodPost, "/Items/"+itemID+"/PlaybackInfo", token,
		`{"SubtitleStreamIndex":-1}`)
	if disabledResponse.Code != http.StatusOK {
		t.Fatalf("disabled subtitle=%d %s", disabledResponse.Code, disabledResponse.Body.String())
	}
	var disabled struct {
		MediaSources []mediaSource `json:"MediaSources"`
	}
	if err := json.Unmarshal(disabledResponse.Body.Bytes(), &disabled); err != nil {
		t.Fatal(err)
	}
	if len(disabled.MediaSources) != 1 ||
		disabled.MediaSources[0].DefaultSubtitleStreamIndex != -1 ||
		!disabled.MediaSources[0].SupportsDirectPlay ||
		!disabled.MediaSources[0].SupportsDirectStream {
		t.Fatalf("disabled source=%+v", disabled)
	}
	noSubtitleMaster := request(http.MethodGet, disabled.MediaSources[0].TranscodingUrl, token, "")
	if noSubtitleMaster.Code != http.StatusOK ||
		strings.Contains(noSubtitleMaster.Body.String(), "#EXT-X-MEDIA:TYPE=SUBTITLES") {
		t.Fatalf("disabled subtitle master=%d %s", noSubtitleMaster.Code, noSubtitleMaster.Body.String())
	}
	probes, err := os.ReadFile(probeLog)
	if err != nil {
		t.Fatal(err)
	}
	if calls := strings.Count(string(probes), "\n"); calls != len(cases)+1 || strings.Contains(string(probes), "-skip_frame") {
		t.Fatalf("expected one metadata probe per PlaybackInfo, got %d calls: %s", calls, probes)
	}

	for _, body := range []string{
		`{"AudioStreamIndex":99}`,
		`{"SubtitleStreamIndex":99}`,
	} {
		if invalid := request(http.MethodPost, "/Items/"+itemID+"/PlaybackInfo", token, body); invalid.Code != http.StatusBadRequest {
			t.Fatalf("invalid selection %s=%d %s", body, invalid.Code, invalid.Body.String())
		}
	}
	if _, err := store.DB.Exec("DELETE FROM user_library_grants WHERE user_id=?", user.ID); err != nil {
		t.Fatal(err)
	}
	if revoked := request(http.MethodGet, lastSubtitleSegmentURL, token, ""); revoked.Code != http.StatusNotFound {
		t.Fatalf("revoked subtitle=%d %s", revoked.Code, revoked.Body.String())
	}
	_ = other
}

func generateEmbyHEVC(t *testing.T, path string) {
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
}

func generateEmbyTrackedSample(t *testing.T, path string) {
	t.Helper()
	embeddedPath := filepath.Join(t.TempDir(), "embedded.srt")
	if err := os.WriteFile(embeddedPath, []byte(
		"1\n00:00:00,000 --> 00:00:02,500\nEmbedded subtitle\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	externalPath := strings.TrimSuffix(path, filepath.Ext(path)) + ".zh.srt"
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
		path,
	}
	if output, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("generate Emby tracked sample: %v: %s", err, output)
	}
}

func mustToolPath(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	return path
}
