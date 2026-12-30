package media

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"kino/internal/autosync"
	"kino/internal/config"
)

var posterID = regexp.MustCompile(`^k_[a-z2-7]{26}$`)

func CachedPoster(kind, id string) (string, string, bool) {
	return cachedFile(kind, id, ".poster")
}

func CachedBackdrop(kind, id string) (string, string, bool) {
	return cachedFile(kind, id, ".backdrop")
}

func cacheRoot() string {
	fallback := os.Getenv("KINO_POSTER_CACHE")
	if dir := config.SyncDir(); dir != "" {
		return autosync.Current(dir, fallback)
	}
	return fallback
}

// CacheVersion identifies the published directory without exposing its path.
func CacheVersion() string {
	if config.SyncDir() == "" {
		return ""
	}
	return rootVersion(cacheRoot())
}

func rootVersion(root string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(root))
	return fmt.Sprintf("%x", h.Sum64())
}

func ArtworkRevision(id string, backdrop bool) string {
	root := cacheRoot()
	if root == "" || !posterID.MatchString(id) {
		return ""
	}
	suffix := ".poster"
	if backdrop {
		suffix = ".backdrop"
	}
	info, err := os.Lstat(filepath.Join(root, id+suffix))
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return "-" + artworkVersion(root, info)
}

func artworkVersion(root string, info os.FileInfo) string {
	return fmt.Sprintf("%s-%x-%x", rootVersion(root), info.ModTime().UnixNano(), info.Size())
}

func cachedFile(kind, id, suffix string) (string, string, bool) {
	root := cacheRoot()
	if root == "" || (kind != "movie" && kind != "series" && kind != "episode" && kind != "library-movies" && kind != "library-series") || !posterID.MatchString(id) {
		return "", "", false
	}
	name := id + suffix
	info, err := os.Lstat(filepath.Join(root, name))
	return root, name, err == nil && info.Mode().IsRegular()
}

func CachedOverview(kind, id, title string, year *int) string {
	root, name, ok := cachedFile(kind, id, ".json")
	if !ok || year == nil {
		return ""
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return ""
	}
	defer dir.Close()
	file, err := dir.Open(name)
	if err != nil {
		return ""
	}
	defer file.Close()
	var record struct {
		Source, Kind, Title, Overview string
		Year                          int
	}
	if json.NewDecoder(io.LimitReader(file, 128<<10)).Decode(&record) != nil || record.Source != "MoviePilot" || record.Kind != kind || record.Title != title || record.Year != *year {
		return ""
	}
	return record.Overview
}

func OpenArtwork(root, relative string) (*os.File, string, string, error) {
	if !filepath.IsLocal(relative) {
		return nil, "", "", ErrPathOutsideRoot
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, "", "", err
	}
	defer dir.Close()
	file, err := dir.Open(relative)
	if err != nil {
		return nil, "", "", err
	}
	fail := func(err error) (*os.File, string, string, error) { file.Close(); return nil, "", "", err }
	info, err := file.Stat()
	if err != nil {
		return fail(err)
	}
	if !info.Mode().IsRegular() || info.Size() > 20<<20 {
		return fail(fmt.Errorf("invalid artwork"))
	}
	_, format, err := image.DecodeConfig(file)
	if err != nil {
		return fail(err)
	}
	if format != "png" && format != "jpeg" {
		return fail(fmt.Errorf("unsupported image"))
	}
	if _, err = file.Seek(0, 0); err != nil {
		return fail(err)
	}
	return file, "image/" + format, fmt.Sprintf("W/%q", artworkVersion(root, info)), nil
}
