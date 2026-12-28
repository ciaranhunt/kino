package emby

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino/internal/auth"
	"kino/internal/httpapi/v1"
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
		SegmentSeconds: 6, SessionTTL: time.Hour,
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
		segmentPath := strings.TrimSuffix(playlistPath, "/index.m3u8") + "/seg-00000.ts"
		segment := request(http.MethodGet, segmentPath, token, nil, "")
		if segment.Code != http.StatusOK || segment.Header().Get("Content-Type") != "video/mp2t" ||
			segment.Body.Len() == 0 || segment.Body.Bytes()[0] != 0x47 {
			t.Fatalf("segment=%d headers=%v bytes=%d", segment.Code, segment.Header(), segment.Body.Len())
		}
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

func mustToolPath(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	return path
}
