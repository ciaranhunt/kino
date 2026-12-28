package scanner

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func Scan(ctx context.Context, root, libraryType string) ([]Discovered, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("stat media root: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("media root must not be a symlink")
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("media root is not a directory")
	}
	var items []Discovered
	parents := make(parentCache)
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		item, ok := ParseVideo(rel, libraryType)
		if !ok {
			return nil
		}
		item.RelativePath = rel
		item.SizeBytes = info.Size()
		item.ModifiedAt = info.ModTime().UTC()
		item.ETag = fmt.Sprintf("%x-%x", info.ModTime().UnixNano(), info.Size())
		item.ContentType = contentType(filepath.Ext(path))
		_ = ApplyLocalMetadata(&item, path)
		if item.ArtworkPath != "" {
			artworkRelative, err := filepath.Rel(root, item.ArtworkPath)
			if err != nil {
				return err
			}
			item.ArtworkPath = filepath.ToSlash(artworkRelative)
		}
		if item.Kind == "episode" {
			fileDir := filepath.Clean(filepath.Dir(path))
			if fileDir != filepath.Clean(root) {
				item.SeasonArtworkPath = item.ArtworkPath
				seriesDir := fileDir
				if isSeasonDirectoryName(filepath.Base(seriesDir)) {
					item.Season = parents.read(fileDir, "season")
					parent := filepath.Clean(filepath.Dir(seriesDir))
					if parent == filepath.Clean(root) {
						seriesDir = ""
					} else {
						seriesDir = parent
					}
				}
				if seriesDir != "" {
					item.Series = parents.read(seriesDir, "tvshow")
					if candidate := artworkPathInDirectory(seriesDir); candidate != "" {
						artworkRelative, err := filepath.Rel(root, candidate)
						if err != nil {
							return err
						}
						item.SeriesArtworkPath = filepath.ToSlash(artworkRelative)
					}
				}
			}
		}
		items = append(items, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	labelParts(items)
	return items, nil
}
func IsWithinRoot(root, candidate string) bool {
	root = filepath.Clean(root)
	candidate = filepath.Clean(candidate)
	rel, err := filepath.Rel(root, candidate)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Keep each file independently playable, including its own progress. Only
// label complete A/B pairs in the same directory with matching suffixes.
var partPattern = regexp.MustCompile(`(?i)-part([ab])(?:[ ._-]|$)`)

func labelParts(items []Discovered) {
	type pair struct{ a, b *Discovered }
	pairs := make(map[string]pair)
	for i := range items {
		item := &items[i]
		name := filepath.Base(item.RelativePath)
		match := partPattern.FindStringSubmatchIndex(name)
		if match == nil {
			continue
		}
		index := len(item.RelativePath) - len(name) + match[2]
		key := item.RelativePath[:index] + item.RelativePath[index+1:]
		p := pairs[key]
		if strings.EqualFold(item.RelativePath[index:index+1], "A") {
			p.a = item
		} else {
			p.b = item
		}
		pairs[key] = p
	}
	for _, p := range pairs {
		if p.a != nil && p.b != nil {
			p.a.Title += " · 分段 A"
			p.b.Title += " · 分段 B"
		}
	}
}
