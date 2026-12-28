package scanner

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxNFOFileBytes = 1 << 20

var errNFOTooLarge = errors.New("NFO metadata file exceeds 1 MiB")

type nfo struct {
	Title   string `xml:"title"`
	Plot    string `xml:"plot"`
	Year    int    `xml:"year"`
	Season  int    `xml:"season"`
	Episode int    `xml:"episode"`
}

func ApplyLocalMetadata(item *Discovered, absolutePath string) error {
	nfoPath := strings.TrimSuffix(absolutePath, filepath.Ext(absolutePath)) + ".nfo"
	var metadataErr error
	if info, err := os.Lstat(nfoPath); err == nil && info.Mode().IsRegular() {
		data, err := readBoundedNFO(nfoPath)
		if err != nil {
			metadataErr = err
		} else {
			var meta nfo
			if err := xml.Unmarshal(data, &meta); err == nil {
				if strings.TrimSpace(meta.Title) != "" {
					item.Title = strings.TrimSpace(meta.Title)
				}
				if meta.Plot != "" {
					item.Overview = strings.TrimSpace(meta.Plot)
				}
				if meta.Year > 0 {
					item.Year = meta.Year
				}
				if meta.Season > 0 {
					item.SeasonNumber = meta.Season
				}
				if meta.Episode > 0 {
					item.EpisodeNumber = meta.Episode
				}
			}
		}
	}
	if item.ArtworkPath == "" {
		item.ArtworkPath = artworkPath(absolutePath)
	}
	return metadataErr
}

func readBoundedNFO(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxNFOFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxNFOFileBytes {
		return nil, errNFOTooLarge
	}
	return data, nil
}
func artworkPath(mediaPath string) string {
	return artworkPathInDirectory(filepath.Dir(mediaPath))
}
func artworkPathInDirectory(dir string) string {
	for _, name := range []string{"poster.jpg", "poster.png", "folder.jpg", "folder.png"} {
		path := filepath.Join(dir, name)
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// A scan may visit hundreds of episodes with the same parent sidecar.
type parentCache map[string]ParentMetadata

func (cache parentCache) read(dir, kind string) ParentMetadata {
	path := filepath.Join(dir, kind+".nfo")
	if meta, ok := cache[path]; ok {
		return meta
	}
	var result ParentMetadata
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		var doc struct {
			XMLName xml.Name
			Title   string `xml:"title"`
			Plot    string `xml:"plot"`
			Year    int    `xml:"year"`
		}
		if data, err := readBoundedNFO(path); err == nil && xml.Unmarshal(data, &doc) == nil && doc.XMLName.Local == kind {
			result = ParentMetadata{Title: strings.TrimSpace(doc.Title), Overview: strings.TrimSpace(doc.Plot), Year: doc.Year}
		}
	}
	cache[path] = result
	return result
}
