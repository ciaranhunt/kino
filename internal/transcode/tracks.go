package transcode

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var convertibleSubtitleCodecs = map[string]bool{
	"subrip":   true,
	"ass":      true,
	"ssa":      true,
	"webvtt":   true,
	"mov_text": true,
}

func selectAudioTrack(tracks []AudioTrack, options PlaybackOptions) (AudioTrack, string, string, error) {
	if len(tracks) == 0 {
		if options.AudioTrackID != "" || options.AudioStreamIndex != nil {
			return AudioTrack{}, "", "", ErrInvalidTrack
		}
		return AudioTrack{}, "", "", nil
	}
	defaultTrack := tracks[0]
	for _, track := range tracks {
		if track.IsDefault {
			defaultTrack = track
			break
		}
	}
	if options.AudioTrackID != "" {
		for _, track := range tracks {
			if track.ID == options.AudioTrackID {
				return track, track.ID, defaultTrack.ID, nil
			}
		}
		return AudioTrack{}, "", "", ErrInvalidTrack
	}
	if options.AudioStreamIndex != nil {
		for _, track := range tracks {
			if track.Index == *options.AudioStreamIndex {
				return track, track.ID, defaultTrack.ID, nil
			}
		}
		return AudioTrack{}, "", "", ErrInvalidTrack
	}
	return defaultTrack, defaultTrack.ID, defaultTrack.ID, nil
}

func selectSubtitleTrack(tracks []SubtitleTrack, options PlaybackOptions) (SubtitleTrack, string, error) {
	if options.SubtitleDisabled {
		return SubtitleTrack{}, "", nil
	}
	if options.SubtitleTrackID != "" {
		for _, track := range tracks {
			if track.ID == options.SubtitleTrackID {
				return track, track.ID, nil
			}
		}
		return SubtitleTrack{}, "", ErrInvalidTrack
	}
	if options.SubtitleSpecified {
		return SubtitleTrack{}, "", ErrInvalidTrack
	}
	if options.SubtitleStreamIndex != nil {
		if *options.SubtitleStreamIndex == -1 {
			return SubtitleTrack{}, "", nil
		}
		for _, track := range tracks {
			if track.Index == *options.SubtitleStreamIndex {
				return track, track.ID, nil
			}
		}
		return SubtitleTrack{}, "", ErrInvalidTrack
	}
	for _, track := range tracks {
		if track.IsDefault && !track.IsForced {
			return track, track.ID, nil
		}
	}
	return SubtitleTrack{}, "", nil
}

// discoverExternalSubtitles only lists the directory containing the media and
// only accepts regular files whose names start with the media basename.
func discoverExternalSubtitles(root, relative string) []SubtitleTrack {
	mediaName := filepath.Base(relative)
	mediaStem := strings.TrimSuffix(mediaName, filepath.Ext(mediaName))
	mediaStemLower := strings.ToLower(mediaStem)
	if mediaStemLower == "" {
		return nil
	}
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer rootFS.Close()
	dir, err := rootFS.Open(filepath.Dir(relative))
	if err != nil {
		return nil
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	tracks := make([]SubtitleTrack, 0, 4)
	for _, entry := range entries {
		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		codec := externalSubtitleCodec(ext)
		if codec == "" {
			continue
		}
		nameWithoutExt := strings.TrimSuffix(name, filepath.Ext(name))
		lowerName := strings.ToLower(nameWithoutExt)
		if !strings.HasPrefix(lowerName, mediaStemLower) {
			continue
		}
		suffix := lowerName[len(mediaStemLower):]
		if suffix != "" && !strings.HasPrefix(suffix, ".") {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		language, isDefault, isForced := parseExternalSubtitleSuffix(suffix)
		tracks = append(tracks, SubtitleTrack{
			Kind: "external", Codec: codec, Language: language, IsDefault: isDefault, IsForced: isForced,
			IsExternal: true, relative: filepath.Join(filepath.Dir(relative), name),
		})
	}
	return tracks
}

func externalSubtitleCodec(ext string) string {
	switch strings.ToLower(ext) {
	case ".srt":
		return "subrip"
	case ".ass", ".ssa":
		return strings.TrimPrefix(strings.ToLower(ext), ".")
	case ".vtt":
		return "webvtt"
	default:
		return ""
	}
}

func parseExternalSubtitleSuffix(suffix string) (language string, isDefault, isForced bool) {
	parts := strings.Split(strings.TrimPrefix(strings.ToLower(suffix), "."), ".")
	languageParts := make([]string, 0, len(parts))
	for _, part := range parts {
		switch part {
		case "":
			continue
		case "default":
			isDefault = true
		case "forced":
			isForced = true
		default:
			languageParts = append(languageParts, part)
		}
	}
	return strings.Join(languageParts, "-"), isDefault, isForced
}

func assignTrackIDs(audio []AudioTrack, subtitles []SubtitleTrack) {
	for index := range audio {
		audio[index].ID = fmt.Sprintf("audio-%d", index)
	}
	for index := range subtitles {
		subtitles[index].ID = fmt.Sprintf("subtitle-%d", index)
	}
}

func findAudioTrack(session *Session, id string) (AudioTrack, bool) {
	if session == nil {
		return AudioTrack{}, false
	}
	for _, track := range session.Profile.AudioTracks {
		if track.ID == id {
			return track, true
		}
	}
	return AudioTrack{}, false
}

func findSubtitleTrack(session *Session, id string) (SubtitleTrack, bool) {
	if session == nil {
		return SubtitleTrack{}, false
	}
	for _, track := range session.Profile.SubtitleTracks {
		if track.ID == id {
			return track, true
		}
	}
	return SubtitleTrack{}, false
}
