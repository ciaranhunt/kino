package transcode

import (
	"bytes"
	"context"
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

const subtitleTimeout = 30 * time.Second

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
	return m.convertSubtitle(ctx, session, trackID, false)
}

func (m *Manager) SubtitleSegment(ctx context.Context, session *Session, trackID string) ([]byte, error) {
	return m.convertSubtitle(ctx, session, trackID, true)
}

func (m *Manager) convertSubtitle(ctx context.Context, session *Session, trackID string, hlsSegment bool) ([]byte, error) {
	if session == nil {
		return nil, ErrNotFound
	}
	track, ok := findSubtitleTrack(session, trackID)
	if !ok {
		return nil, ErrNotFound
	}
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

	runCtx, cancel := context.WithTimeout(ctx, subtitleTimeout)
	defer cancel()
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
	output, err := runBoundedLimit(runCtx, m.cfg.FFmpeg, args, input, maxSubtitleBytes)
	if err != nil {
		if errors.Is(err, ErrTooLarge) || ctx.Err() != nil {
			return nil, err
		}
		return nil, errors.New("subtitle conversion failed")
	}
	if !validWebVTT(output) {
		return nil, errors.New("subtitle conversion returned invalid WebVTT")
	}
	if hlsSegment {
		output = withTimestampMap(output)
	}
	return output, nil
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
