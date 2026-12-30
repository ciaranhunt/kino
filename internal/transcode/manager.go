package transcode

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino/internal/media"
)

var (
	ErrDisabled     = errors.New("transcoding is disabled")
	ErrBusy         = errors.New("transcode capacity is busy")
	ErrNotFound     = errors.New("playback session or variant not found")
	ErrInvalidTrack = errors.New("playback track is not available")
	ErrTooLarge     = errors.New("transcoded output exceeded the safety limit")
)

const (
	defaultSegmentSeconds = 6.0
	maxSegmentBytes       = 64 << 20
	maxSubtitleBytes      = 32 << 20
	maxActiveSessions     = 256
)

type Config struct {
	Mode            string
	Hardware        string
	FFmpeg          string
	FFprobe         string
	MaxConcurrency  int
	SegmentSeconds  float64
	SessionTTL      time.Duration
	SubtitleCache   string
	SubtitleTimeout time.Duration
	VAAPIDevice     string
	NVENCDevice     string
	QSVDevice       string
}

func LoadConfig() (Config, error) {
	cfg := Config{
		Mode:            envOr("KINO_TRANSCODE", "auto"),
		Hardware:        envOr("KINO_HWACCEL", "auto"),
		MaxConcurrency:  2,
		SegmentSeconds:  defaultSegmentSeconds,
		SessionTTL:      2 * time.Hour,
		SubtitleCache:   strings.TrimSpace(os.Getenv("KINO_SUBTITLE_CACHE")),
		SubtitleTimeout: defaultSubtitleTimeout,
		VAAPIDevice:     envOr("KINO_VAAPI_DEVICE", "/dev/dri/renderD128"),
		NVENCDevice:     envOr("KINO_NVENC_DEVICE", "/dev/nvidia0"),
		QSVDevice:       envOr("KINO_QSV_DEVICE", "/dev/dri/renderD128"),
	}
	if cfg.SubtitleCache == "" {
		if database := strings.TrimSpace(os.Getenv("KINO_DATABASE")); database != "" {
			cfg.SubtitleCache = filepath.Join(filepath.Dir(database), "subtitle-cache")
		}
	}
	var err error
	if cfg.FFmpeg, err = resolveTool(envOr("KINO_FFMPEG", "ffmpeg")); err != nil {
		cfg.FFmpeg = ""
	}
	if cfg.FFprobe, err = resolveTool(envOr("KINO_FFPROBE", "ffprobe")); err != nil {
		cfg.FFprobe = ""
	}
	switch strings.ToLower(cfg.Mode) {
	case "auto", "disabled", "software":
		cfg.Mode = strings.ToLower(cfg.Mode)
	default:
		return Config{}, fmt.Errorf("KINO_TRANSCODE must be auto, disabled, or software")
	}
	switch strings.ToLower(cfg.Hardware) {
	case "auto", "none", "vaapi", "nvenc", "qsv":
		cfg.Hardware = strings.ToLower(cfg.Hardware)
	default:
		return Config{}, fmt.Errorf("KINO_HWACCEL must be auto, none, vaapi, nvenc, or qsv")
	}
	if value := strings.TrimSpace(envOr("KINO_TRANSCODE_CONCURRENCY", "")); value != "" {
		n, parseErr := strconv.Atoi(value)
		if parseErr != nil || n < 1 || n > 16 {
			return Config{}, fmt.Errorf("KINO_TRANSCODE_CONCURRENCY must be between 1 and 16")
		}
		cfg.MaxConcurrency = n
	}
	if value := strings.TrimSpace(envOr("KINO_HLS_SEGMENT_SECONDS", "")); value != "" {
		seconds, parseErr := strconv.ParseFloat(value, 64)
		if parseErr != nil || seconds < 2 || seconds > 12 {
			return Config{}, fmt.Errorf("KINO_HLS_SEGMENT_SECONDS must be between 2 and 12")
		}
		cfg.SegmentSeconds = seconds
	}
	return cfg, nil
}

func resolveTool(value string) (string, error) {
	if path, err := exec.LookPath(value); err == nil {
		return path, nil
	}
	if filepath.IsAbs(value) {
		if _, err := os.Stat(value); err == nil {
			return value, nil
		}
	}
	return "", fmt.Errorf("%s was not found", value)
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

type SourceProfile struct {
	Container        string          `json:"container"`
	DurationMs       int64           `json:"durationMs"`
	Width            int             `json:"width"`
	Height           int             `json:"height"`
	VideoCodec       string          `json:"videoCodec"`
	AudioCodec       string          `json:"audioCodec,omitempty"`
	AudioTracks      []AudioTrack    `json:"audioTracks,omitempty"`
	SubtitleTracks   []SubtitleTrack `json:"subtitleTracks,omitempty"`
	VideoStreamIndex int             `json:"-"`
	HasVideo         bool            `json:"-"`
	HasAudio         bool            `json:"-"`
	CopySegments     bool            `json:"-"`
}

type AudioTrack struct {
	ID            string `json:"id"`
	Index         int    `json:"streamIndex"`
	Codec         string `json:"codec"`
	Profile       string `json:"profile,omitempty"`
	Language      string `json:"language,omitempty"`
	Title         string `json:"title,omitempty"`
	Channels      int    `json:"channels,omitempty"`
	ChannelLayout string `json:"channelLayout,omitempty"`
	IsDefault     bool   `json:"isDefault"`
}

type SubtitleTrack struct {
	ID         string `json:"id"`
	Index      int    `json:"streamIndex"`
	Kind       string `json:"kind"`
	Codec      string `json:"codec"`
	Language   string `json:"language,omitempty"`
	Title      string `json:"title,omitempty"`
	IsDefault  bool   `json:"isDefault"`
	IsForced   bool   `json:"isForced,omitempty"`
	IsExternal bool   `json:"isExternal"`
	relative   string
}

type PlaybackOptions struct {
	SkipKeyframeScan    bool
	AudioTrackID        string
	AudioStreamIndex    *int
	SubtitleTrackID     string
	SubtitleSpecified   bool
	SubtitleDisabled    bool
	SubtitleStreamIndex *int
}

type Variant struct {
	ID        string `json:"id"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Bandwidth int    `json:"bandwidth"`
	VideoCopy bool   `json:"-"`
	AudioCopy bool   `json:"-"`
}

type Session struct {
	ID                 string
	UserID             string
	ItemID             string
	Profile            SourceProfile
	Variants           []Variant
	SelectedAudioID    string
	SelectedSubtitleID string
	DefaultAudioID     string
	ExpiresAt          time.Time
	root               string
	relative           string
}

type Manager struct {
	cfg           Config
	mu            sync.Mutex
	sessions      map[string]*Session
	slots         chan struct{}
	hardwareMu    sync.Mutex
	hardwareReady bool
	hardware      string
	subtitleMu    sync.Mutex
	subtitleJobs  map[string]*subtitleJob
}

func NewManager(cfg Config) *Manager {
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = 1
	}
	if cfg.SegmentSeconds <= 0 {
		cfg.SegmentSeconds = defaultSegmentSeconds
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 2 * time.Hour
	}
	if cfg.SubtitleTimeout <= 0 {
		cfg.SubtitleTimeout = defaultSubtitleTimeout
	}
	return &Manager{
		cfg: cfg, sessions: make(map[string]*Session), slots: make(chan struct{}, cfg.MaxConcurrency),
		subtitleJobs: make(map[string]*subtitleJob),
	}
}

func (m *Manager) Enabled() bool {
	return m != nil && m.cfg.Mode != "disabled" && m.cfg.FFmpeg != "" && m.cfg.FFprobe != ""
}

func (m *Manager) CreateSession(ctx context.Context, userID, itemID string, stream *media.Stream) (*Session, error) {
	return m.CreateSessionWithOptions(ctx, userID, itemID, stream, PlaybackOptions{})
}

func (m *Manager) CreateSessionWithOptions(ctx context.Context, userID, itemID string, stream *media.Stream, options PlaybackOptions) (*Session, error) {
	if !m.Enabled() {
		return nil, ErrDisabled
	}
	profile, err := m.probe(ctx, stream.Root, stream.Relative)
	if err != nil || !profile.HasVideo || profile.DurationMs <= 0 || profile.Width <= 0 || profile.Height <= 0 {
		if err == nil {
			err = errors.New("source profile is incomplete")
		}
		return nil, err
	}
	if !options.SkipKeyframeScan && strings.EqualFold(profile.VideoCodec, "h264") {
		profile.CopySegments = m.keyframesAligned(ctx, stream.Root, stream.Relative, profile.DurationMs)
	}
	audio, selectedAudioID, defaultAudioID, err := selectAudioTrack(profile.AudioTracks, options)
	if err != nil {
		return nil, err
	}
	_, selectedSubtitleID, err := selectSubtitleTrack(profile.SubtitleTracks, options)
	if err != nil {
		return nil, err
	}
	profile.HasAudio = audio.ID != ""
	if profile.HasAudio {
		// The selected track drives copy/transcode and direct-play decisions.
		// The complete list remains in AudioTracks for clients.
		profile.AudioCodec = audio.Codec
	} else {
		profile.AudioCodec = ""
	}
	variants := variantsFor(profile)
	if len(variants) == 0 {
		return nil, errors.New("source has no playable video")
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	session := &Session{
		ID: id, UserID: userID, ItemID: itemID, Profile: profile, Variants: variants,
		SelectedAudioID: selectedAudioID, SelectedSubtitleID: selectedSubtitleID,
		DefaultAudioID: defaultAudioID,
		ExpiresAt:      time.Now().Add(m.cfg.SessionTTL), root: stream.Root, relative: stream.Relative,
	}
	m.addSession(session)
	return session, nil
}

func (m *Manager) addSession(session *Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(time.Now())
	for len(m.sessions) >= maxActiveSessions {
		var oldestID string
		var oldestExpiry time.Time
		for id, existing := range m.sessions {
			if oldestID == "" || existing.ExpiresAt.Before(oldestExpiry) {
				oldestID = id
				oldestExpiry = existing.ExpiresAt
			}
		}
		delete(m.sessions, oldestID)
	}
	m.sessions[session.ID] = session
}

func (m *Manager) Lookup(id string) (*Session, bool) {
	if m == nil {
		return nil, false
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(now)
	session, ok := m.sessions[id]
	if !ok || now.After(session.ExpiresAt) {
		return nil, false
	}
	return session, true
}

func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	clear(m.sessions)
	m.mu.Unlock()
}

// Stop releases a playback session immediately. Subsequent requests for the
// session are treated as expired.
func (m *Manager) Stop(id string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

func (m *Manager) cleanupLocked(now time.Time) {
	for id, session := range m.sessions {
		if now.After(session.ExpiresAt) {
			delete(m.sessions, id)
		}
	}
}

func randomID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func (m *Manager) probe(ctx context.Context, root, relative string) (SourceProfile, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	output, err := m.runProbe(probeCtx, root, relative, []string{
		"-v", "error", "-protocol_whitelist", "file,pipe",
		"-print_format", "json", "-show_format", "-show_streams",
	})
	if err != nil || len(output) > 2<<20 {
		return SourceProfile{}, errors.New("could not probe source media")
	}
	var result struct {
		Streams []struct {
			Index         int    `json:"index"`
			CodecType     string `json:"codec_type"`
			CodecName     string `json:"codec_name"`
			Profile       string `json:"profile"`
			Width         int    `json:"width"`
			Height        int    `json:"height"`
			Channels      int    `json:"channels"`
			ChannelLayout string `json:"channel_layout"`
			Disposition   struct {
				Default int `json:"default"`
				Forced  int `json:"forced"`
			} `json:"disposition"`
			Tags struct {
				Language string `json:"language"`
				Title    string `json:"title"`
			} `json:"tags"`
		} `json:"streams"`
		Format struct {
			FormatName string `json:"format_name"`
			Duration   string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return SourceProfile{}, errors.New("could not parse source media")
	}
	profile := SourceProfile{Container: primaryContainer(result.Format.FormatName, relative)}
	if duration, err := strconv.ParseFloat(result.Format.Duration, 64); err == nil && duration > 0 {
		profile.DurationMs = int64(duration * 1000)
	}
	maxStreamIndex := 0
	for _, stream := range result.Streams {
		maxStreamIndex = max(maxStreamIndex, stream.Index)
		switch stream.CodecType {
		case "video":
			if !profile.HasVideo {
				profile.HasVideo = true
				profile.VideoCodec = strings.ToLower(stream.CodecName)
				profile.Width, profile.Height = stream.Width, stream.Height
				profile.VideoStreamIndex = stream.Index
			}
		case "audio":
			profile.HasAudio = true
			profile.AudioTracks = append(profile.AudioTracks, AudioTrack{
				Index: stream.Index, Codec: strings.ToLower(stream.CodecName),
				Profile:  strings.TrimSpace(stream.Profile),
				Language: strings.TrimSpace(stream.Tags.Language),
				Title:    strings.TrimSpace(stream.Tags.Title),
				Channels: stream.Channels, ChannelLayout: strings.TrimSpace(stream.ChannelLayout),
				IsDefault: stream.Disposition.Default != 0,
			})
		case "subtitle":
			codec := strings.ToLower(stream.CodecName)
			if convertibleSubtitleCodecs[codec] {
				profile.SubtitleTracks = append(profile.SubtitleTracks, SubtitleTrack{
					Index: stream.Index, Kind: "embedded", Codec: codec,
					Language:  strings.TrimSpace(stream.Tags.Language),
					Title:     strings.TrimSpace(stream.Tags.Title),
					IsDefault: stream.Disposition.Default != 0,
					IsForced:  stream.Disposition.Forced != 0,
				})
			}
		}
	}
	external := discoverExternalSubtitles(root, relative)
	for index := range external {
		external[index].Index = maxStreamIndex + 1 + index
		profile.SubtitleTracks = append(profile.SubtitleTracks, external[index])
	}
	assignTrackIDs(profile.AudioTracks, profile.SubtitleTracks)
	if len(profile.AudioTracks) > 0 {
		selected := profile.AudioTracks[0]
		for _, track := range profile.AudioTracks {
			if track.IsDefault {
				selected = track
				break
			}
		}
		profile.AudioCodec = selected.Codec
	}
	return profile, nil
}

func (m *Manager) runProbe(ctx context.Context, root, relative string, args []string) ([]byte, error) {
	stream, err := media.OpenStream(root, relative, "")
	if err != nil {
		return nil, err
	}
	defer stream.File.Close()
	commandArgs := append(append([]string(nil), args...), "/proc/self/fd/3")
	cmd := exec.CommandContext(ctx, m.cfg.FFprobe, commandArgs...)
	cmd.ExtraFiles = []*os.File{stream.File}
	return cmd.Output()
}

func primaryContainer(value, relative string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	names := strings.Split(value, ",")
	for _, name := range names {
		switch strings.TrimSpace(name) {
		case "matroska":
			if strings.EqualFold(filepath.Ext(relative), ".webm") {
				return "webm"
			}
			return "mkv"
		case "mp4", "mov", "m4a", "3gp", "3g2", "mj2":
			return "mp4"
		case "mpegts":
			return "ts"
		}
	}
	if len(names) > 0 {
		return strings.TrimSpace(names[0])
	}
	return ""
}

func (m *Manager) keyframesAligned(ctx context.Context, root, relative string, durationMs int64) bool {
	segmentMs := int64(m.cfg.SegmentSeconds * 1000)
	if durationMs <= segmentMs || segmentMs <= 0 {
		return true
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	output, err := m.runProbe(probeCtx, root, relative, []string{
		"-v", "error", "-protocol_whitelist", "file,pipe",
		"-select_streams", "v:0", "-skip_frame", "nokey",
		"-show_entries", "frame=best_effort_timestamp_time",
		"-of", "csv=p=0",
	})
	if err != nil {
		return false
	}
	keyframes := make([]float64, 0, 64)
	for _, line := range strings.Fields(string(output)) {
		seconds, parseErr := strconv.ParseFloat(strings.TrimSpace(line), 64)
		if parseErr == nil && seconds >= 0 {
			keyframes = append(keyframes, seconds)
		}
	}
	if len(keyframes) == 0 {
		return false
	}
	tolerance := 0.15
	for boundary := m.cfg.SegmentSeconds; boundary*1000 < float64(durationMs)-500; boundary += m.cfg.SegmentSeconds {
		found := false
		for _, keyframe := range keyframes {
			if keyframe >= boundary-tolerance && keyframe <= boundary+tolerance {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func variantsFor(profile SourceProfile) []Variant {
	if profile.Width <= 0 || profile.Height <= 0 {
		return nil
	}
	targets := []struct {
		height int
	}{
		{1080},
		{720},
		{480},
	}
	aspect := float64(profile.Width) / float64(profile.Height)
	variants := make([]Variant, 0, 3)
	seen := make(map[int]bool)
	for _, target := range targets {
		height := target.height
		if profile.Height < height {
			height = profile.Height
		}
		if seen[height] {
			continue
		}
		seen[height] = true
		width := int(float64(height) * aspect)
		width = max(2, width-(width%2))
		height = max(2, height-(height%2))
		videoCopy := strings.EqualFold(profile.VideoCodec, "h264") && width == profile.Width && height == profile.Height
		audioCopy := !profile.HasAudio || strings.EqualFold(profile.AudioCodec, "aac")
		variants = append(variants, Variant{
			ID: strconv.Itoa(height) + "p", Width: width, Height: height,
			Bandwidth: bandwidthForHeight(height), VideoCopy: videoCopy && profile.CopySegments, AudioCopy: audioCopy,
		})
	}
	return variants
}

func bandwidthForHeight(height int) int {
	switch {
	case height >= 1080:
		return 5_000_000
	case height >= 720:
		return 2_800_000
	case height >= 480:
		return 1_200_000
	default:
		bandwidth := height * 2_500
		if bandwidth < 400_000 {
			return 400_000
		}
		return bandwidth
	}
}

func (m *Manager) MasterPlaylist(session *Session) []byte {
	var body strings.Builder
	body.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	body.WriteString("#EXT-X-INDEPENDENT-SEGMENTS\n")
	hasSubtitle := false
	if track, ok := findSubtitleTrack(session, session.SelectedSubtitleID); ok {
		hasSubtitle = true
		body.WriteString("#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"subs\",NAME=\"")
		body.WriteString(quotePlaylistValue(subtitleDisplayTitle(track)))
		body.WriteString("\"")
		if track.Language != "" {
			body.WriteString(",LANGUAGE=\"")
			body.WriteString(quotePlaylistValue(track.Language))
			body.WriteString("\"")
		}
		body.WriteString(",DEFAULT=YES,AUTOSELECT=YES")
		if track.IsForced {
			body.WriteString(",FORCED=YES")
		}
		body.WriteString(",URI=\"subtitles/")
		body.WriteString(track.ID)
		body.WriteString("/index.m3u8\"\n")
	}
	for _, variant := range session.Variants {
		body.WriteString("#EXT-X-STREAM-INF:BANDWIDTH=")
		body.WriteString(strconv.Itoa(variant.Bandwidth))
		body.WriteString(",RESOLUTION=")
		body.WriteString(strconv.Itoa(variant.Width))
		body.WriteByte('x')
		body.WriteString(strconv.Itoa(variant.Height))
		if hasSubtitle {
			body.WriteString(",SUBTITLES=\"subs\"")
		}
		body.WriteByte('\n')
		body.WriteString(variant.ID)
		body.WriteString("/index.m3u8\n")
	}
	return []byte(body.String())
}

func (m *Manager) VariantPlaylist(session *Session, variantID string) ([]byte, error) {
	if _, ok := findVariant(session, variantID); !ok {
		return nil, ErrNotFound
	}
	segmentCount := segmentCount(session.Profile.DurationMs, m.cfg.SegmentSeconds)
	var body strings.Builder
	body.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-MEDIA-SEQUENCE:0\n")
	body.WriteString("#EXT-X-INDEPENDENT-SEGMENTS\n")
	body.WriteString("#EXT-X-TARGETDURATION:")
	body.WriteString(strconv.FormatInt(int64(m.cfg.SegmentSeconds+0.999), 10))
	body.WriteByte('\n')
	for index := 0; index < segmentCount; index++ {
		startMs := int64(float64(index) * m.cfg.SegmentSeconds * 1000)
		durationMs := min(session.Profile.DurationMs-startMs, int64(m.cfg.SegmentSeconds*1000))
		if durationMs <= 0 {
			break
		}
		body.WriteString("#EXTINF:")
		body.WriteString(fmt.Sprintf("%.3f", float64(durationMs)/1000))
		body.WriteString(",\n")
		body.WriteString(fmt.Sprintf("seg-%05d.ts\n", index))
	}
	body.WriteString("#EXT-X-ENDLIST\n")
	return []byte(body.String()), nil
}

func segmentCount(durationMs int64, seconds float64) int {
	segmentMs := int64(seconds * 1000)
	if durationMs <= 0 || segmentMs <= 0 {
		return 0
	}
	return int((durationMs + segmentMs - 1) / segmentMs)
}

func findVariant(session *Session, id string) (Variant, bool) {
	for _, variant := range session.Variants {
		if variant.ID == id {
			return variant, true
		}
	}
	return Variant{}, false
}

func (m *Manager) Segment(ctx context.Context, session *Session, variantID string, index int) ([]byte, error) {
	if session == nil || index < 0 || index >= segmentCount(session.Profile.DurationMs, m.cfg.SegmentSeconds) {
		return nil, ErrNotFound
	}
	variant, ok := findVariant(session, variantID)
	if !ok {
		return nil, ErrNotFound
	}
	select {
	case m.slots <- struct{}{}:
	default:
		return nil, ErrBusy
	}
	defer func() { <-m.slots }()

	startMs := int64(float64(index) * m.cfg.SegmentSeconds * 1000)
	durationMs := min(session.Profile.DurationMs-startMs, int64(m.cfg.SegmentSeconds*1000))
	stream, err := media.OpenStream(session.root, session.relative, "")
	if err != nil {
		return nil, ErrNotFound
	}
	defer stream.File.Close()

	candidates := []string{""}
	if !variant.VideoCopy {
		if selected := m.selectHardware(ctx); selected != "" {
			candidates = []string{selected, ""}
		}
	}
	var lastErr error
	for _, hardware := range candidates {
		if _, err := stream.File.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		args := m.segmentArgs(session, variant, startMs, durationMs, hardware)
		runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		output, err := runBounded(runCtx, m.cfg.FFmpeg, args, stream.File)
		cancel()
		if err == nil && len(output) > 0 {
			return output, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			err = errors.New("transcode produced no output")
		}
		lastErr = err
		if hardware != "" {
			m.disableHardware(hardware)
		}
	}
	if lastErr == nil {
		lastErr = errors.New("transcoding failed")
	}
	return nil, lastErr
}

func (m *Manager) selectHardware(ctx context.Context) string {
	if m.cfg.Mode == "software" || m.cfg.Hardware == "none" {
		return ""
	}
	m.hardwareMu.Lock()
	defer m.hardwareMu.Unlock()
	if m.hardwareReady {
		return m.hardware
	}
	probeCtx := context.WithoutCancel(ctx)
	var candidates []string
	if m.cfg.Hardware == "auto" {
		candidates = []string{"vaapi", "nvenc", "qsv"}
	} else {
		candidates = []string{m.cfg.Hardware}
	}
	for _, candidate := range candidates {
		if m.hardwareAvailable(probeCtx, candidate) {
			m.hardware = candidate
			m.hardwareReady = true
			return candidate
		}
	}
	m.hardwareReady = true
	return ""
}

func (m *Manager) hardwareAvailable(ctx context.Context, hardware string) bool {
	switch hardware {
	case "vaapi":
		if _, err := os.Stat(m.cfg.VAAPIDevice); err != nil {
			return false
		}
	case "qsv":
		if _, err := os.Stat(m.cfg.QSVDevice); err != nil {
			return false
		}
	case "nvenc":
		if _, err := os.Stat(m.cfg.NVENCDevice); err != nil {
			return false
		}
	default:
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	args := []string{
		"-hide_banner", "-nostdin", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:r=24", "-t", "0.25",
	}
	switch hardware {
	case "vaapi":
		args = append(args,
			"-vaapi_device", m.cfg.VAAPIDevice,
			"-vf", "format=nv12,hwupload",
			"-c:v", "h264_vaapi",
		)
	case "nvenc":
		args = append(args, "-c:v", "h264_nvenc")
	case "qsv":
		args = append(args,
			"-init_hw_device", "qsv=hw:"+m.cfg.QSVDevice,
			"-filter_hw_device", "hw",
			"-vf", "format=nv12,hwupload=extra_hw_frames=64",
			"-c:v", "h264_qsv",
		)
	}
	args = append(args, "-f", "null", "-")
	return exec.CommandContext(probeCtx, m.cfg.FFmpeg, args...).Run() == nil
}

func (m *Manager) disableHardware(hardware string) {
	m.hardwareMu.Lock()
	defer m.hardwareMu.Unlock()
	m.hardwareReady = true
	if m.hardware == hardware {
		m.hardware = ""
	}
}

func (m *Manager) segmentArgs(session *Session, variant Variant, startMs, durationMs int64, hardware string) []string {
	start := float64(startMs) / 1000
	duration := float64(durationMs) / 1000
	args := []string{
		"-hide_banner", "-nostdin", "-loglevel", "error",
		"-protocol_whitelist", "file,pipe",
		"-ss", strconv.FormatFloat(start, 'f', 3, 64),
		"-t", strconv.FormatFloat(duration, 'f', 3, 64),
		"-i", "/proc/self/fd/3",
		"-map", "0:v:0",
	}
	if session.Profile.HasAudio {
		if track, ok := findAudioTrack(session, session.SelectedAudioID); ok {
			args = append(args, "-map", fmt.Sprintf("0:%d", track.Index))
		} else {
			args = append(args, "-map", "0:a:0?")
		}
	}
	if variant.VideoCopy {
		args = append(args, "-c:v", "copy")
	} else {
		switch hardware {
		case "vaapi":
			args = append(args,
				"-vaapi_device", m.cfg.VAAPIDevice,
				"-vf", fmt.Sprintf("format=nv12,hwupload,scale_vaapi=w=%d:h=%d", variant.Width, variant.Height),
				"-c:v", "h264_vaapi",
				"-qp", "23",
			)
		case "nvenc":
			args = append(args,
				"-vf", fmt.Sprintf("scale=%d:%d", variant.Width, variant.Height),
				"-c:v", "h264_nvenc", "-preset", "p4", "-cq", "23",
			)
		case "qsv":
			args = append(args,
				"-init_hw_device", "qsv=hw:"+m.cfg.QSVDevice,
				"-filter_hw_device", "hw",
				"-vf", fmt.Sprintf("scale=%d:%d,format=nv12,hwupload=extra_hw_frames=64", variant.Width, variant.Height),
				"-c:v", "h264_qsv", "-global_quality", "23",
			)
		default:
			args = append(args,
				"-vf", fmt.Sprintf("scale=%d:%d", variant.Width, variant.Height),
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p",
			)
		}
		args = append(args,
			"-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%g)", m.cfg.SegmentSeconds),
		)
		args = append(args,
			"-maxrate", strconv.Itoa(variant.Bandwidth),
			"-bufsize", strconv.Itoa(variant.Bandwidth*2),
			"-g", strconv.Itoa(int(m.cfg.SegmentSeconds*24)),
		)
	}
	if session.Profile.HasAudio {
		if variant.AudioCopy {
			args = append(args, "-c:a", "copy")
		} else {
			args = append(args, "-c:a", "aac", "-b:a", "128k", "-ac", "2")
		}
	}
	args = append(args, "-sn", "-dn", "-f", "mpegts", "pipe:1")
	return args
}

type boundedBuffer struct {
	bytes.Buffer
	limit int
	err   error
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		b.err = ErrTooLarge
		return 0, b.err
	}
	return b.Buffer.Write(p)
}

func runBounded(ctx context.Context, executable string, args []string, input *os.File) ([]byte, error) {
	return runBoundedLimit(ctx, executable, args, input, maxSegmentBytes)
}

func runBoundedLimit(ctx context.Context, executable string, args []string, input *os.File, limit int) ([]byte, error) {
	var output boundedBuffer
	output.limit = limit
	cmd := exec.CommandContext(ctx, executable, args...)
	if input != nil {
		cmd.ExtraFiles = []*os.File{input}
	}
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		if errors.Is(output.err, ErrTooLarge) {
			return nil, ErrTooLarge
		}
		return nil, err
	}
	if errors.Is(output.err, ErrTooLarge) {
		return nil, ErrTooLarge
	}
	if output.Len() == 0 {
		return nil, errors.New("empty output")
	}
	return append([]byte(nil), output.Bytes()...), nil
}

func (p SourceProfile) DirectPlayable() bool {
	if !p.HasVideo || !strings.EqualFold(p.VideoCodec, "h264") {
		return false
	}
	if p.HasAudio && !strings.EqualFold(p.AudioCodec, "aac") && !strings.EqualFold(p.AudioCodec, "mp3") {
		return false
	}
	switch strings.ToLower(p.Container) {
	case "mp4", "mov", "m4v", "mkv", "webm":
		return true
	default:
		return false
	}
}

func Recommendation(profile SourceProfile) (recommended, reason string) {
	if profile.DirectPlayable() {
		return "direct", "client_compatible"
	}
	if !profile.HasVideo {
		return "direct", "no_video"
	}
	if !strings.EqualFold(profile.VideoCodec, "h264") {
		return "hls", "video_codec"
	}
	if profile.HasAudio && !strings.EqualFold(profile.AudioCodec, "aac") && !strings.EqualFold(profile.AudioCodec, "mp3") {
		return "hls", "audio_codec"
	}
	return "hls", "container"
}

// Recommendation accounts for the audio track bound to this temporary session.
// The source profile's audio codec already reflects that selection. A different
// but otherwise compatible track still requires HLS because direct playback
// would expose the file's original default audio stream.
func (session *Session) Recommendation() (recommended, reason string) {
	if session == nil {
		return "direct", "no_video"
	}
	recommended, reason = Recommendation(session.Profile)
	if recommended == "direct" &&
		session.SelectedAudioID != "" &&
		session.DefaultAudioID != "" &&
		session.SelectedAudioID != session.DefaultAudioID {
		return "hls", "audio_track"
	}
	return recommended, reason
}
