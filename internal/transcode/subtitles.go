package transcode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"kino/internal/media"
)

const defaultSubtitleTimeout = 10 * time.Minute

type subtitleJob struct {
	done chan struct{}
	data []byte
	err  error
}

func (m *Manager) SubtitlePlaylist(session *Session, trackID string) ([]byte, error) {
	if _, ok := findSubtitleTrack(session, trackID); !ok {
		return nil, ErrNotFound
	}
	duration := float64(session.Profile.DurationMs) / 1000
	if duration <= 0 {
		return nil, ErrNotFound
	}
	targetDuration := max(1, int(duration+0.999))
	var body strings.Builder
	body.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-PLAYLIST-TYPE:VOD\n")
	body.WriteString("#EXT-X-TARGETDURATION:")
	body.WriteString(strconv.Itoa(targetDuration))
	body.WriteString("\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:")
	body.WriteString(fmt.Sprintf("%.3f", duration))
	body.WriteString(",\n00000.vtt\n#EXT-X-ENDLIST\n")
	return []byte(body.String()), nil
}

func (m *Manager) SubtitleWebVTT(ctx context.Context, session *Session, trackID string) ([]byte, error) {
	return m.subtitleData(ctx, session, trackID)
}

func (m *Manager) SubtitleSegment(ctx context.Context, session *Session, trackID string) ([]byte, error) {
	data, err := m.subtitleData(ctx, session, trackID)
	if err != nil {
		return nil, err
	}
	return withTimestampMap(data), nil
}

func (m *Manager) subtitleData(ctx context.Context, session *Session, trackID string) ([]byte, error) {
	if session == nil {
		return nil, ErrNotFound
	}
	track, ok := findSubtitleTrack(session, trackID)
	if !ok {
		return nil, ErrNotFound
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key, cachePath := m.subtitleCacheIdentity(session, track)
	if cachePath != "" {
		if data, ok := readSubtitleCache(cachePath); ok {
			return data, nil
		}
	}

	m.subtitleMu.Lock()
	job := m.subtitleJobs[key]
	if job == nil {
		job = &subtitleJob{done: make(chan struct{})}
		m.subtitleJobs[key] = job
		go m.runSubtitleJob(job, key, cachePath, session, track)
	}
	m.subtitleMu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-job.done:
	}
	if job.err != nil {
		return nil, job.err
	}
	return append([]byte(nil), job.data...), nil
}

func (m *Manager) runSubtitleJob(job *subtitleJob, key, cachePath string, session *Session, track SubtitleTrack) {
	runCtx, cancel := context.WithTimeout(context.Background(), m.cfg.SubtitleTimeout)
	defer cancel()
	data, err := m.extractSubtitle(runCtx, session, track)
	if err == nil && cachePath != "" {
		_ = writeSubtitleCache(cachePath, data)
	}
	m.subtitleMu.Lock()
	delete(m.subtitleJobs, key)
	m.subtitleMu.Unlock()
	job.data = data
	job.err = err
	close(job.done)
}

func (m *Manager) extractSubtitle(ctx context.Context, session *Session, track SubtitleTrack) ([]byte, error) {
	var input *os.File
	mapSpecifier := "0:" + strconv.Itoa(track.Index)
	if track.IsExternal {
		relative := track.relative
		file, err := openSubtitleFile(session.root, relative)
		if err != nil {
			return nil, errors.New("could not open external subtitle")
		}
		input = file
		mapSpecifier = "0:s:0"
	} else {
		stream, err := media.OpenStream(session.root, session.relative, "")
		if err != nil {
			return nil, errors.New("could not open subtitle source")
		}
		input = stream.File
	}
	defer input.Close()

	args := []string{
		"-hide_banner", "-nostdin", "-loglevel", "error",
		"-protocol_whitelist", "file,pipe",
		"-i", "/proc/self/fd/3",
		"-map", mapSpecifier,
		"-vn", "-an", "-dn",
		"-c:s", "webvtt",
		"-f", "webvtt",
		"pipe:1",
	}
	output, err := runBoundedLimit(ctx, m.cfg.FFmpeg, args, input, maxSubtitleBytes)
	if err != nil {
		if errors.Is(err, ErrTooLarge) {
			return nil, err
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("subtitle conversion timed out: %w", context.DeadlineExceeded)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("subtitle conversion failed")
	}
	if !validWebVTT(output) {
		return nil, errors.New("subtitle conversion returned invalid WebVTT")
	}
	return output, nil
}

func (m *Manager) subtitleCacheIdentity(session *Session, track SubtitleTrack) (string, string) {
	source := filepath.Join(session.root, session.relative)
	if track.IsExternal {
		source = filepath.Join(session.root, track.relative)
	}
	var size int64
	var modified int64
	if info, err := os.Stat(source); err == nil {
		size = info.Size()
		modified = info.ModTime().UnixNano()
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf(
		"v1\x00%s\x00%d\x00%d\x00%d\x00%s\x00%t",
		source, size, modified, track.Index, track.Codec, track.IsExternal,
	)))
	key := fmt.Sprintf("%x", sum)
	if strings.TrimSpace(m.cfg.SubtitleCache) == "" {
		return key, ""
	}
	return key, filepath.Join(m.cfg.SubtitleCache, key+".vtt")
}

func readSubtitleCache(path string) ([]byte, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxSubtitleBytes {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || !validWebVTT(data) {
		return nil, false
	}
	return data, true
}

func writeSubtitleCache(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".subtitle-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err = temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

func openSubtitleFile(root, relative string) (*os.File, error) {
	if !filepath.IsLocal(relative) || strings.Contains(relative, "\\") {
		return nil, errors.New("subtitle path is outside the media root")
	}
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer rootFS.Close()
	file, err := rootFS.OpenFile(relative, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("subtitle must be a regular file")
	}
	return file, nil
}

func validWebVTT(data []byte) bool {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	return bytes.HasPrefix(data, []byte("WEBVTT")) &&
		(len(data) == len("WEBVTT") || data[len("WEBVTT")] == '\n' || data[len("WEBVTT")] == '\r')
}

func withTimestampMap(data []byte) []byte {
	normalized := strings.ReplaceAll(string(data), "\r\n", "\n")
	firstLineEnd := strings.IndexByte(normalized, '\n')
	if firstLineEnd < 0 {
		return data
	}
	headerEnd := strings.Index(normalized, "\n\n")
	header := normalized
	if headerEnd >= 0 {
		header = normalized[:headerEnd]
	}
	if strings.Contains(header, "X-TIMESTAMP-MAP=") {
		return []byte(normalized)
	}
	rest := strings.TrimPrefix(normalized[firstLineEnd+1:], "\n")
	return []byte("WEBVTT\nX-TIMESTAMP-MAP=LOCAL:00:00:00.000,MPEGTS:0\n\n" + rest)
}

func subtitleDisplayTitle(track SubtitleTrack) string {
	if track.Title != "" {
		return track.Title
	}
	if track.Language != "" {
		return track.Language
	}
	if track.IsExternal {
		return "External subtitle"
	}
	return "Subtitle"
}

func quotePlaylistValue(value string) string {
	replacer := strings.NewReplacer(
		"\\", "\\\\",
		"\"", "\\\"",
		"\r", " ",
		"\n", " ",
	)
	return replacer.Replace(value)
}
