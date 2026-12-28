package transcode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino/internal/media"
)

func TestLoadConfigValidation(t *testing.T) {
	t.Setenv("KINO_FFMPEG", "/bin/true")
	t.Setenv("KINO_FFPROBE", "/bin/true")
	t.Setenv("KINO_TRANSCODE", "software")
	t.Setenv("KINO_HWACCEL", "none")
	t.Setenv("KINO_TRANSCODE_CONCURRENCY", "3")
	t.Setenv("KINO_HLS_SEGMENT_SECONDS", "4")
	databasePath := filepath.Join(t.TempDir(), "kino.sqlite")
	t.Setenv("KINO_DATABASE", databasePath)
	t.Setenv("KINO_SUBTITLE_CACHE", "")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != "software" || cfg.Hardware != "none" || cfg.MaxConcurrency != 3 || cfg.SegmentSeconds != 4 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.SubtitleCache != filepath.Join(filepath.Dir(databasePath), "subtitle-cache") ||
		cfg.SubtitleTimeout != defaultSubtitleTimeout {
		t.Fatalf("unexpected subtitle config: %+v", cfg)
	}
	t.Setenv("KINO_TRANSCODE", "bogus")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected invalid mode error")
	}
}

func TestVariantsFor(t *testing.T) {
	profile := SourceProfile{
		Width: 1920, Height: 1080, VideoCodec: "h264", AudioCodec: "aac",
		HasVideo: true, HasAudio: true, CopySegments: true,
	}
	variants := variantsFor(profile)
	if len(variants) != 3 {
		t.Fatalf("variants=%d want 3", len(variants))
	}
	if variants[0].ID != "1080p" || variants[0].Bandwidth != 5_000_000 || !variants[0].VideoCopy {
		t.Fatalf("unexpected top variant: %+v", variants[0])
	}
	if variants[1].ID != "720p" || variants[1].Bandwidth != 2_800_000 || variants[1].VideoCopy {
		t.Fatalf("unexpected middle variant: %+v", variants[1])
	}
	profile.CopySegments = false
	if variantsFor(profile)[0].VideoCopy {
		t.Fatal("unaligned source must not copy video")
	}
	profile.Width, profile.Height = 640, 360
	if got := variantsFor(profile); len(got) != 1 || got[0].ID != "360p" ||
		got[0].Height != 360 || got[0].Bandwidth != 900_000 {
		t.Fatalf("low resolution variants: %+v", got)
	}
}

func TestSelectedAlternativeAudioForcesHLS(t *testing.T) {
	session := &Session{
		Profile: SourceProfile{
			Container: "mkv", VideoCodec: "h264", AudioCodec: "aac",
			HasVideo: true, HasAudio: true,
		},
		DefaultAudioID:  "audio-0",
		SelectedAudioID: "audio-1",
	}
	if recommended, reason := session.Recommendation(); recommended != "hls" || reason != "audio_track" {
		t.Fatalf("alternative compatible track recommendation=%s/%s", recommended, reason)
	}
}

func TestSessionExpiryStopAndConcurrency(t *testing.T) {
	manager := NewManager(Config{Mode: "disabled", SessionTTL: 20 * time.Millisecond})
	if _, err := manager.CreateSession(context.Background(), "u", "i", nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled create err=%v", err)
	}
	session := &Session{ID: "session", UserID: "u", ItemID: "i", ExpiresAt: time.Now().Add(20 * time.Millisecond)}
	manager.sessions[session.ID] = session
	if _, ok := manager.Lookup("session"); !ok {
		t.Fatal("fresh session missing")
	}
	time.Sleep(30 * time.Millisecond)
	if _, ok := manager.Lookup("session"); ok {
		t.Fatal("expired session remained available")
	}
	manager.sessions[session.ID] = session
	manager.Stop(session.ID)
	if _, ok := manager.Lookup(session.ID); ok {
		t.Fatal("stopped session remained available")
	}

	busy := NewManager(Config{Mode: "software", MaxConcurrency: 1})
	busy.slots <- struct{}{}
	defer func() { <-busy.slots }()
	if _, err := busy.Segment(context.Background(), &Session{
		Profile: SourceProfile{DurationMs: 1000}, Variants: []Variant{{ID: "720p"}},
	}, "720p", 0); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy segment err=%v", err)
	}
}

func TestSessionLimitEvictsOldestSession(t *testing.T) {
	manager := NewManager(Config{SessionTTL: time.Hour})
	base := time.Now().Add(time.Hour)
	for index := 0; index < maxActiveSessions; index++ {
		manager.sessions[string(rune(index+1))] = &Session{ExpiresAt: base.Add(time.Duration(index) * time.Second)}
	}
	manager.addSession(&Session{ID: "new", ExpiresAt: base.Add(2 * time.Hour)})
	if len(manager.sessions) != maxActiveSessions {
		t.Fatalf("session count=%d want %d", len(manager.sessions), maxActiveSessions)
	}
	if _, ok := manager.sessions[string(rune(1))]; ok {
		t.Fatal("oldest session was not evicted")
	}
	if _, ok := manager.sessions["new"]; !ok {
		t.Fatal("new session was not retained")
	}
}

func TestRealTranscodeRemuxAndAdaptiveSegments(t *testing.T) {
	requireFFmpeg(t)
	root := t.TempDir()
	manager := NewManager(Config{
		Mode: "software", Hardware: "none", FFmpeg: mustTool(t, "ffmpeg"),
		FFprobe: mustTool(t, "ffprobe"), MaxConcurrency: 2,
		SegmentSeconds: 6, SessionTTL: time.Hour,
	})

	copyPath := filepath.Join(root, "Copy (2026).mkv")
	runFFmpeg(t,
		"-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=24",
		"-f", "lavfi", "-i", "sine=sample_rate=48000",
		"-t", "19", "-c:v", "libx264", "-preset", "ultrafast",
		"-g", "144", "-keyint_min", "144", "-sc_threshold", "0",
		"-pix_fmt", "yuv420p", "-c:a", "aac", copyPath,
	)
	copyStream := openTestStream(t, root, filepath.Base(copyPath))
	defer copyStream.File.Close()
	copySession, err := manager.CreateSession(context.Background(), "user", "copy", copyStream)
	if err != nil {
		t.Fatal(err)
	}
	if copySession.Profile.VideoCodec != "h264" || copySession.Profile.AudioCodec != "aac" {
		t.Fatalf("copy profile: %+v", copySession.Profile)
	}
	if len(copySession.Variants) != 2 {
		t.Fatalf("copy variants=%d want 2: %+v", len(copySession.Variants), copySession.Variants)
	}
	if !copySession.Variants[0].VideoCopy || !copySession.Variants[0].AudioCopy {
		t.Fatalf("aligned H264/AAC top variant should remux: %+v", copySession.Variants[0])
	}
	master := string(manager.MasterPlaylist(copySession))
	if strings.Count(master, "#EXT-X-STREAM-INF") != 2 || !strings.Contains(master, "#EXT-X-INDEPENDENT-SEGMENTS") {
		t.Fatalf("master playlist: %s", master)
	}
	playlist, err := manager.VariantPlaylist(copySession, copySession.Variants[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(playlist), "#EXTINF:") != 4 || !strings.Contains(string(playlist), "#EXT-X-ENDLIST") {
		t.Fatalf("variant playlist: %s", playlist)
	}
	copySegment, err := manager.Segment(context.Background(), copySession, copySession.Variants[0].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := probeSegment(t, copySegment)
	assertCodec(t, info, "video", "h264", 1280, 720)
	assertCodec(t, info, "audio", "aac", 0, 0)
	lastSegment, err := manager.Segment(context.Background(), copySession, copySession.Variants[0].ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(lastSegment) == 0 {
		t.Fatal("last segment was empty")
	}

	audioPath := filepath.Join(root, "Audio (2026).ts")
	runFFmpeg(t, "-i", copyPath, "-c:v", "copy", "-c:a", "ac3", audioPath)
	audioStream := openTestStream(t, root, filepath.Base(audioPath))
	defer audioStream.File.Close()
	audioSession, err := manager.CreateSession(context.Background(), "user", "audio", audioStream)
	if err != nil {
		t.Fatal(err)
	}
	if audioSession.Profile.AudioCodec != "ac3" {
		t.Fatalf("audio profile: %+v", audioSession.Profile)
	}
	audioSegment, err := manager.Segment(context.Background(), audioSession, audioSession.Variants[0].ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	audioInfo := probeSegment(t, audioSegment)
	assertCodec(t, audioInfo, "video", "h264", 1280, 720)
	assertCodec(t, audioInfo, "audio", "aac", 0, 0)

	hevcPath := filepath.Join(root, "Encode (2026).mkv")
	runFFmpeg(t,
		"-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=24",
		"-f", "lavfi", "-i", "sine=sample_rate=48000",
		"-t", "8", "-c:v", "libx265", "-preset", "ultrafast",
		"-pix_fmt", "yuv420p", "-c:a", "eac3", hevcPath,
	)
	hevcStream := openTestStream(t, root, filepath.Base(hevcPath))
	defer hevcStream.File.Close()
	hevcSession, err := manager.CreateSession(context.Background(), "user", "hevc", hevcStream)
	if err != nil {
		t.Fatal(err)
	}
	if hevcSession.Profile.VideoCodec != "hevc" || len(hevcSession.Variants) != 2 {
		t.Fatalf("HEVC session: %+v", hevcSession)
	}
	if hevcSession.Variants[0].VideoCopy || hevcSession.Variants[1].VideoCopy {
		t.Fatalf("HEVC variants must encode: %+v", hevcSession.Variants)
	}
	hevcSegment, err := manager.Segment(context.Background(), hevcSession, hevcSession.Variants[1].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	hevcInfo := probeSegment(t, hevcSegment)
	assertCodec(t, hevcInfo, "video", "h264", 852, 480)
	assertCodec(t, hevcInfo, "audio", "aac", 0, 0)

	silentPath := filepath.Join(root, "Silent (2026).mp4")
	runFFmpeg(t,
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24",
		"-t", "4", "-c:v", "libx264", "-preset", "ultrafast",
		"-pix_fmt", "yuv420p", "-an", silentPath,
	)
	silentStream := openTestStream(t, root, filepath.Base(silentPath))
	defer silentStream.File.Close()
	silentSession, err := manager.CreateSession(context.Background(), "user", "silent", silentStream)
	if err != nil {
		t.Fatal(err)
	}
	silentSegment, err := manager.Segment(context.Background(), silentSession, silentSession.Variants[0].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	silentInfo := probeSegment(t, silentSegment)
	assertCodec(t, silentInfo, "video", "h264", 320, 180)
	if hasCodec(silentInfo, "audio", "aac") {
		t.Fatal("silent output unexpectedly has audio")
	}
}

func TestMultipleAudioTracksAndTextSubtitles(t *testing.T) {
	requireFFmpeg(t)
	root := t.TempDir()
	manager := NewManager(Config{
		Mode: "software", Hardware: "none", FFmpeg: mustTool(t, "ffmpeg"),
		FFprobe: mustTool(t, "ffprobe"), MaxConcurrency: 2,
		SegmentSeconds: 6, SessionTTL: time.Hour,
	})
	embeddedPath := filepath.Join(root, "embedded.srt")
	if err := os.WriteFile(embeddedPath, []byte(
		"1\n00:00:00,000 --> 00:00:02,500\nEmbedded subtitle\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	externalPath := filepath.Join(root, "Sample.ZH.srt")
	if err := os.WriteFile(externalPath, []byte(
		"1\n00:00:00,000 --> 00:00:02,500\nExternal subtitle\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(externalPath, filepath.Join(root, "Sample.link.srt")); err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(root, "Sample.mkv")
	runFFmpeg(t,
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=24",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=44100",
		"-i", embeddedPath,
		"-map", "0:v:0", "-map", "1:a:0", "-map", "2:a:0", "-map", "3:s:0",
		"-t", "6", "-c:v", "libx264", "-preset", "ultrafast",
		"-g", "144", "-keyint_min", "144", "-sc_threshold", "0", "-pix_fmt", "yuv420p",
		"-c:a:0", "aac", "-b:a:0", "128k", "-c:a:1", "ac3", "-b:a:1", "128k",
		"-metadata:s:a:0", "language=zho", "-disposition:a:0", "default",
		"-metadata:s:a:1", "language=eng", "-disposition:a:1", "0",
		"-c:s", "subrip", "-metadata:s:s:0", "language=eng", "-disposition:s:0", "default",
		mediaPath,
	)
	stream := openTestStream(t, root, filepath.Base(mediaPath))
	defer stream.File.Close()

	defaultSession, err := manager.CreateSession(context.Background(), "user", "item", stream)
	if err != nil {
		t.Fatal(err)
	}
	if len(defaultSession.Profile.AudioTracks) != 2 ||
		len(defaultSession.Profile.SubtitleTracks) != 2 {
		t.Fatalf("tracks: audio=%+v subtitles=%+v",
			defaultSession.Profile.AudioTracks, defaultSession.Profile.SubtitleTracks)
	}
	if defaultSession.SelectedAudioID != "audio-0" ||
		defaultSession.SelectedSubtitleID != "subtitle-0" {
		t.Fatalf("default selection audio=%q subtitle=%q",
			defaultSession.SelectedAudioID, defaultSession.SelectedSubtitleID)
	}
	if defaultSession.Profile.AudioTracks[1].Language != "eng" ||
		defaultSession.Profile.AudioTracks[1].Codec != "ac3" ||
		!defaultSession.Profile.SubtitleTracks[0].IsDefault ||
		defaultSession.Profile.SubtitleTracks[0].Kind != "embedded" ||
		!defaultSession.Profile.SubtitleTracks[1].IsExternal ||
		defaultSession.Profile.SubtitleTracks[1].Kind != "external" ||
		defaultSession.Profile.SubtitleTracks[1].Language != "zh" {
		t.Fatalf("unexpected track metadata: %+v %+v",
			defaultSession.Profile.AudioTracks, defaultSession.Profile.SubtitleTracks)
	}
	if recommended, reason := defaultSession.Recommendation(); recommended != "direct" || reason != "client_compatible" {
		t.Fatalf("default recommendation=%s/%s", recommended, reason)
	}

	externalID := defaultSession.Profile.SubtitleTracks[1].ID
	selected, err := manager.CreateSessionWithOptions(context.Background(), "user", "item", stream, PlaybackOptions{
		AudioTrackID: "audio-1", SubtitleTrackID: externalID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if recommended, reason := selected.Recommendation(); recommended != "hls" || reason != "audio_codec" {
		t.Fatalf("selected recommendation=%s/%s", recommended, reason)
	}
	if selected.Variants[0].AudioCopy {
		t.Fatalf("selected AC-3 audio should be transcoded: %+v", selected.Variants[0])
	}
	segment, err := manager.Segment(context.Background(), selected, selected.Variants[0].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	segmentInfo := probeSegment(t, segment)
	assertCodec(t, segmentInfo, "video", "h264", 640, 360)
	assertCodec(t, segmentInfo, "audio", "aac", 0, 0)
	if rate := audioSampleRate(t, segmentInfo); rate != "44100" {
		t.Fatalf("selected audio sample rate=%q want 44100; streams=%+v", rate, segmentInfo.Streams)
	}

	master := string(manager.MasterPlaylist(selected))
	for _, expected := range []string{
		`#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs"`,
		`SUBTITLES="subs"`,
		`URI="subtitles/` + externalID + `/index.m3u8"`,
	} {
		if !strings.Contains(master, expected) {
			t.Fatalf("master missing %q: %s", expected, master)
		}
	}
	playlist, err := manager.SubtitlePlaylist(selected, externalID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(playlist), "#EXT-X-PLAYLIST-TYPE:VOD") ||
		!strings.Contains(string(playlist), "00000.vtt") {
		t.Fatalf("subtitle playlist: %s", playlist)
	}
	externalVTT, err := manager.SubtitleWebVTT(context.Background(), selected, externalID)
	if err != nil {
		t.Fatal(err)
	}
	if !validWebVTT(externalVTT) || !strings.Contains(string(externalVTT), "External subtitle") {
		t.Fatalf("external WebVTT: %s", externalVTT)
	}
	embeddedVTT, err := manager.SubtitleWebVTT(context.Background(), selected, "subtitle-0")
	if err != nil {
		t.Fatal(err)
	}
	if !validWebVTT(embeddedVTT) || !strings.Contains(string(embeddedVTT), "Embedded subtitle") {
		t.Fatalf("embedded WebVTT: %s", embeddedVTT)
	}
	subtitleSegment, err := manager.SubtitleSegment(context.Background(), selected, externalID)
	if err != nil {
		t.Fatal(err)
	}
	if !validWebVTT(subtitleSegment) ||
		!strings.Contains(string(subtitleSegment), "X-TIMESTAMP-MAP=LOCAL:00:00:00.000,MPEGTS:0") {
		t.Fatalf("HLS subtitle segment: %s", subtitleSegment)
	}

	for _, invalid := range []PlaybackOptions{
		{AudioTrackID: "audio-9"},
		{SubtitleTrackID: "subtitle-9"},
		{AudioStreamIndex: intPointer(99)},
		{SubtitleStreamIndex: intPointer(99)},
	} {
		if _, err := manager.CreateSessionWithOptions(context.Background(), "user", "item", stream, invalid); !errors.Is(err, ErrInvalidTrack) {
			t.Fatalf("invalid options %+v err=%v", invalid, err)
		}
	}
}

func TestSubtitleCacheDeduplicatesExtractionAndMapsHLS(t *testing.T) {
	root := t.TempDir()
	subtitlePath := filepath.Join(root, "Movie.srt")
	if err := os.WriteFile(subtitlePath, []byte(
		"1\n00:00:00,000 --> 00:00:02,500\nCached subtitle\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	countPath := filepath.Join(root, "calls")
	ffmpegPath := filepath.Join(root, "fake-ffmpeg")
	script := "#!/bin/sh\nprintf x >> '" + countPath + "'\n" +
		"printf 'WEBVTT\\n\\n00:00:00.000 --> 00:00:02.500\\nCached subtitle\\n'\n"
	if err := os.WriteFile(ffmpegPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(root, "cache")
	manager := NewManager(Config{
		FFmpeg: ffmpegPath, SubtitleCache: cacheDir, SubtitleTimeout: time.Minute,
	})
	session := &Session{
		root: root, relative: "Movie.mkv",
		Profile: SourceProfile{
			DurationMs: 5000,
			SubtitleTracks: []SubtitleTrack{{
				ID: "subtitle-0", Index: 5, Kind: "external", Codec: "subrip", IsExternal: true,
				relative: "Movie.srt",
			}},
		},
	}

	first, err := manager.SubtitleWebVTT(context.Background(), session, "subtitle-0")
	if err != nil {
		t.Fatal(err)
	}
	if !validWebVTT(first) || !strings.Contains(string(first), "Cached subtitle") {
		t.Fatalf("first WebVTT: %s", first)
	}
	second, err := manager.SubtitleWebVTT(context.Background(), session, "subtitle-0")
	if err != nil {
		t.Fatal(err)
	}
	if string(second) != string(first) {
		t.Fatalf("cached WebVTT changed: %s", second)
	}
	segment, err := manager.SubtitleSegment(context.Background(), session, "subtitle-0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(segment), "X-TIMESTAMP-MAP=LOCAL:00:00:00.000,MPEGTS:0") {
		t.Fatalf("HLS subtitle segment: %s", segment)
	}

	restarted := NewManager(Config{
		FFmpeg: ffmpegPath, SubtitleCache: cacheDir, SubtitleTimeout: time.Minute,
	})
	if _, err := restarted.SubtitleWebVTT(context.Background(), session, "subtitle-0"); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(countPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "x" {
		t.Fatalf("FFmpeg calls=%q want 1", calls)
	}
	if matches, err := filepath.Glob(filepath.Join(cacheDir, "*.vtt")); err != nil || len(matches) != 1 {
		t.Fatalf("subtitle cache files=%v err=%v", matches, err)
	}
}

func TestSubtitleTimeoutReturnsDeadlineExceeded(t *testing.T) {
	root := t.TempDir()
	subtitlePath := filepath.Join(root, "Movie.srt")
	if err := os.WriteFile(subtitlePath, []byte(
		"1\n00:00:00,000 --> 00:00:02,500\nSlow subtitle\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	ffmpegPath := filepath.Join(root, "slow-ffmpeg")
	if err := os.WriteFile(ffmpegPath, []byte("#!/bin/sh\nexec sleep 2\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(Config{
		FFmpeg: ffmpegPath, SubtitleCache: filepath.Join(root, "cache"),
		SubtitleTimeout: 30 * time.Millisecond,
	})
	session := &Session{
		root: root, relative: "Movie.mkv",
		Profile: SourceProfile{
			DurationMs: 5000,
			SubtitleTracks: []SubtitleTrack{{
				ID: "subtitle-0", Index: 5, Kind: "external", Codec: "subrip", IsExternal: true,
				relative: "Movie.srt",
			}},
		},
	}
	started := time.Now()
	_, err := manager.SubtitleWebVTT(context.Background(), session, "subtitle-0")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout error=%v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
}

func TestTextSubtitleFormatsConvertAndImageCodecsAreExcluded(t *testing.T) {
	requireFFmpeg(t)
	root := t.TempDir()
	manager := NewManager(Config{
		Mode: "software", Hardware: "none", FFmpeg: mustTool(t, "ffmpeg"),
		FFprobe: mustTool(t, "ffprobe"), MaxConcurrency: 2,
		SegmentSeconds: 6, SessionTTL: time.Hour,
	})
	mediaPath := filepath.Join(root, "Formats.mkv")
	runFFmpeg(t,
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24",
		"-f", "lavfi", "-i", "sine=sample_rate=48000",
		"-t", "3", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", mediaPath,
	)
	ass := `[Script Info]
ScriptType: v4.00+
PlayResX: 640
PlayResY: 360

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,0,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:02.50,Default,,0,0,0,,ASS subtitle
`
	ssa := `[Script Info]
ScriptType: v4.00
PlayResX: 640
PlayResY: 360

[V4 Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, TertiaryColour, BackColour, Bold, Italic, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, AlphaLevel, Encoding
Style: Default,Arial,20,16777215,255,0,0,0,0,1,2,0,2,10,10,10,0,1

[Events]
Format: Marked, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: Marked=0,0:00:00.00,0:00:02.50,Default,,0,0,0,,SSA subtitle
`
	vtt := "WEBVTT\n\n00:00:00.000 --> 00:00:02.500\nWebVTT subtitle\n"
	for name, content := range map[string]string{
		"Formats.en.ass":  ass,
		"Formats.fr.ssa":  ssa,
		"Formats.ja.vtt":  vtt,
		"Formats.zho.srt": "1\n00:00:00,000 --> 00:00:02,500\nSRT subtitle\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stream := openTestStream(t, root, filepath.Base(mediaPath))
	defer stream.File.Close()
	session, err := manager.CreateSession(context.Background(), "user", "formats", stream)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Profile.SubtitleTracks) != 4 {
		t.Fatalf("subtitle tracks: %+v", session.Profile.SubtitleTracks)
	}
	seenCodecs := make(map[string]bool)
	for _, track := range session.Profile.SubtitleTracks {
		seenCodecs[track.Codec] = true
		converted, err := manager.SubtitleWebVTT(context.Background(), session, track.ID)
		if err != nil {
			t.Fatalf("convert %s (%s): %v", track.ID, track.Codec, err)
		}
		if !validWebVTT(converted) || !strings.Contains(string(converted), "subtitle") {
			t.Fatalf("converted %s: %s", track.Codec, converted)
		}
	}
	for _, codec := range []string{"subrip", "ass", "ssa", "webvtt"} {
		if !seenCodecs[codec] {
			t.Fatalf("missing convertible codec %s in %+v", codec, session.Profile.SubtitleTracks)
		}
	}
	for _, imageCodec := range []string{"hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle"} {
		if convertibleSubtitleCodecs[imageCodec] {
			t.Fatalf("image subtitle codec %s must be excluded", imageCodec)
		}
	}

	embeddedSRT := filepath.Join(root, "mov-text.srt")
	if err := os.WriteFile(embeddedSRT, []byte(
		"1\n00:00:00,000 --> 00:00:02,500\nEmbedded mov_text subtitle\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	movTextPath := filepath.Join(root, "Embedded.mp4")
	runFFmpeg(t,
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24",
		"-f", "lavfi", "-i", "sine=sample_rate=48000",
		"-i", embeddedSRT,
		"-map", "0:v:0", "-map", "1:a:0", "-map", "2:s:0",
		"-t", "3", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-c:s", "mov_text", movTextPath,
	)
	movTextStream := openTestStream(t, root, filepath.Base(movTextPath))
	defer movTextStream.File.Close()
	movTextSession, err := manager.CreateSession(context.Background(), "user", "mov-text", movTextStream)
	if err != nil {
		t.Fatal(err)
	}
	if len(movTextSession.Profile.SubtitleTracks) != 1 ||
		movTextSession.Profile.SubtitleTracks[0].Codec != "mov_text" ||
		movTextSession.Profile.SubtitleTracks[0].IsExternal {
		t.Fatalf("mov_text tracks: %+v", movTextSession.Profile.SubtitleTracks)
	}
	converted, err := manager.SubtitleWebVTT(context.Background(), movTextSession, "subtitle-0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(converted), "Embedded mov_text subtitle") {
		t.Fatalf("mov_text WebVTT: %s", converted)
	}
}

func TestHardwareProbeFallsBackToSoftware(t *testing.T) {
	requireFFmpeg(t)
	root := t.TempDir()
	path := filepath.Join(root, "fallback.mkv")
	runFFmpeg(t,
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=24",
		"-t", "2", "-c:v", "libx265", "-preset", "ultrafast",
		"-pix_fmt", "yuv420p", path,
	)
	manager := NewManager(Config{
		Mode: "auto", Hardware: "vaapi", FFmpeg: mustTool(t, "ffmpeg"),
		FFprobe: mustTool(t, "ffprobe"), SegmentSeconds: 6,
		VAAPIDevice: filepath.Join(root, "missing-render-node"),
	})
	if got := manager.selectHardware(context.Background()); got != "" {
		t.Fatalf("missing VAAPI device selected %q", got)
	}
	stream := openTestStream(t, root, filepath.Base(path))
	defer stream.File.Close()
	session, err := manager.CreateSession(context.Background(), "user", "item", stream)
	if err != nil {
		t.Fatal(err)
	}
	segment, err := manager.Segment(context.Background(), session, session.Variants[0].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := probeSegment(t, segment)
	assertCodec(t, info, "video", "h264", 640, 360)
}

func TestRuntimeHardwareFailureFallsBackAndStaysDisabled(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not installed")
	}
	root := t.TempDir()
	sourcePath := filepath.Join(root, "sample.mkv")
	if err := os.WriteFile(sourcePath, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, "calls.log")
	scriptPath := filepath.Join(root, "fake-ffmpeg")
	script := `#!/bin/sh
case "$*" in
  *"-f null -"*) exit 0 ;;
  *h264_vaapi*)
    dd if=/proc/self/fd/3 of=/dev/null bs=1 count=4 2>/dev/null || true
    printf '%s\n' "$*" >> "$FAKE_FFMPEG_LOG"
    exit 1
    ;;
  *libx264*)
    printf '%s\n' "$*" >> "$FAKE_FFMPEG_LOG"
    byte=$(dd if=/proc/self/fd/3 bs=1 count=1 2>/dev/null)
    [ "$byte" = "0" ] || exit 1
    printf x
    exit 0
    ;;
esac
exit 1
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_FFMPEG_LOG", logPath)
	manager := NewManager(Config{
		Mode: "auto", Hardware: "vaapi", FFmpeg: scriptPath,
		VAAPIDevice: root, SegmentSeconds: 6, MaxConcurrency: 1,
	})
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := manager.selectHardware(cancelled); got != "vaapi" {
		t.Fatalf("cancelled first request poisoned hardware probe: %q", got)
	}
	session := &Session{
		Profile:  SourceProfile{DurationMs: 6000, HasVideo: true, HasAudio: true},
		Variants: []Variant{{ID: "720p", Width: 1280, Height: 720, Bandwidth: 2_800_000}},
		root:     root,
		relative: filepath.Base(sourcePath),
	}
	if _, err := manager.Segment(cancelled, session, "720p", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled segment err=%v", err)
	}
	if got := manager.selectHardware(context.Background()); got != "vaapi" {
		t.Fatalf("cancelled segment disabled hardware: %q", got)
	}
	for index := 0; index < 2; index++ {
		output, err := manager.Segment(context.Background(), session, "720p", 0)
		if err != nil || string(output) != "x" {
			t.Fatalf("segment %d output=%q err=%v", index, output, err)
		}
	}
	calls, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(calls), "h264_vaapi"); got != 1 {
		t.Fatalf("hardware attempts=%d want 1: %s", got, calls)
	}
	if got := strings.Count(string(calls), "libx264"); got != 2 {
		t.Fatalf("software attempts=%d want 2: %s", got, calls)
	}
	_ = shell
}

func TestQSVUsesItsOwnDevicePath(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(Config{
		Mode: "auto", Hardware: "qsv", FFmpeg: mustTool(t, "ffmpeg"),
		FFprobe: mustTool(t, "ffprobe"), SegmentSeconds: 6,
		VAAPIDevice: "/dev/null",
		QSVDevice:   filepath.Join(root, "missing-qsv-device"),
	})
	if manager.hardwareAvailable(context.Background(), "qsv") {
		t.Fatal("QSV probe accepted a missing QSV device because the VAAPI path existed")
	}
}

func TestVAAPIHardwareEncodingWhenExplicitlyEnabled(t *testing.T) {
	device := os.Getenv("KINO_TEST_VAAPI_DEVICE")
	if device == "" {
		t.Skip("set KINO_TEST_VAAPI_DEVICE to run a real VAAPI encode")
	}
	requireFFmpeg(t)
	if _, err := os.Stat(device); err != nil {
		t.Skipf("VAAPI device unavailable: %v", err)
	}
	root := t.TempDir()
	path := filepath.Join(root, "vaapi.mkv")
	runFFmpeg(t,
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=24",
		"-t", "2", "-c:v", "libx265", "-preset", "ultrafast",
		"-pix_fmt", "yuv420p", path,
	)
	manager := NewManager(Config{
		Mode: "auto", Hardware: "auto", FFmpeg: mustTool(t, "ffmpeg"),
		FFprobe: mustTool(t, "ffprobe"), SegmentSeconds: 6,
		VAAPIDevice: device, NVENCDevice: "/dev/null", QSVDevice: device,
	})
	if got := manager.selectHardware(context.Background()); got != "vaapi" {
		t.Fatalf("selected hardware=%q want vaapi", got)
	}
	stream := openTestStream(t, root, filepath.Base(path))
	defer stream.File.Close()
	session, err := manager.CreateSession(context.Background(), "user", "item", stream)
	if err != nil {
		t.Fatal(err)
	}
	segment, err := manager.Segment(context.Background(), session, session.Variants[0].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := probeSegment(t, segment)
	assertCodec(t, info, "video", "h264", 640, 360)
}

func requireFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
}

func mustTool(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func runFFmpeg(t *testing.T, args ...string) {
	t.Helper()
	commandArgs := append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)
	cmd := exec.Command("ffmpeg", commandArgs...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg failed: %v: %s", err, output)
	}
}

func openTestStream(t *testing.T, root, relative string) *media.Stream {
	t.Helper()
	stream, err := media.OpenStream(root, relative, "video/test")
	if err != nil {
		t.Fatal(err)
	}
	return stream
}

type segmentInfo struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		CodecType  string `json:"codec_type"`
		CodecName  string `json:"codec_name"`
		Width      int    `json:"width"`
		Height     int    `json:"height"`
		SampleRate string `json:"sample_rate"`
	} `json:"streams"`
}

func probeSegment(t *testing.T, data []byte) segmentInfo {
	t.Helper()
	path := filepath.Join(t.TempDir(), "segment.ts")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(
		"ffprobe", "-v", "error", "-show_format", "-show_streams", "-of", "json", path,
	).Output()
	if err != nil {
		t.Fatalf("probe segment: %v", err)
	}
	var info segmentInfo
	if err := json.Unmarshal(output, &info); err != nil {
		t.Fatal(err)
	}
	return info
}

func assertCodec(t *testing.T, info segmentInfo, kind, codec string, width, height int) {
	t.Helper()
	for _, stream := range info.Streams {
		if stream.CodecType == kind && stream.CodecName == codec &&
			(width == 0 || stream.Width == width) && (height == 0 || stream.Height == height) {
			return
		}
	}
	t.Fatalf("missing %s/%s %dx%d in %+v", kind, codec, width, height, info)
}

func hasCodec(info segmentInfo, kind, codec string) bool {
	for _, stream := range info.Streams {
		if stream.CodecType == kind && stream.CodecName == codec {
			return true
		}
	}
	return false
}

func audioSampleRate(t *testing.T, info segmentInfo) string {
	t.Helper()
	for _, stream := range info.Streams {
		if stream.CodecType == "audio" {
			return stream.SampleRate
		}
	}
	t.Fatalf("missing audio stream in %+v", info)
	return ""
}

func intPointer(value int) *int {
	return &value
}
