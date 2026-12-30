package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var versionName = regexp.MustCompile(`^v-[0-9a-f]{32}$`)

const versionMarker = ".kino-sync-version"

func currentCache(root string) (string, error) {
	path := filepath.Join(root, "current")
	stat, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return root, nil
	}
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 35 {
		return "", errors.New("invalid cache pointer")
	}
	data, err := os.ReadFile(path)
	name := strings.TrimSuffix(string(data), "\n")
	if err != nil || !versionName.MatchString(name) {
		return "", errors.New("invalid cache version")
	}
	active := filepath.Join(root, name)
	stat, err = os.Lstat(active)
	if err != nil || !stat.IsDir() {
		return "", errors.New("missing or unsafe cache version")
	}
	return active, nil
}

func (w worker) publishVersion() error {
	previous, err := currentCache(w.cache)
	if err != nil {
		return err
	}
	if err := cleanTemporaryFiles(w.cache, ".kino-current-"); err != nil {
		return err
	}
	if err := pruneCache(w.cache, previous); err != nil {
		return err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	name := fmt.Sprintf("v-%x", id)
	stage := filepath.Join(w.cache, ".kino-stage-"+name)
	if err := os.Mkdir(stage, 0700); err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	config := w.config
	config.stage = filepath.Join(stage, "content")
	config.previous = previous
	config.images = &artwork{}
	config.refresh = true
	if err := w.sync(config); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(config.stage, versionMarker), []byte(name), 0600); err != nil {
		return err
	}
	destination := filepath.Join(w.cache, name)
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return errors.New("cache version already exists")
	}
	if err := os.Rename(config.stage, destination); err != nil {
		return err
	}
	if err := replaceFile(w.cache, "current", ".kino-current-", []byte(name)); err != nil {
		os.RemoveAll(destination)
		return err
	}
	return nil
}

// Before publishing, keep the active version and one predecessor. Only remove
// versions created by this worker, never the original flat cache.
func pruneCache(root, active string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var history []os.FileInfo
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(root, name)
		if !entry.IsDir() || path == active {
			continue
		}
		if suffix, ok := strings.CutPrefix(name, ".kino-stage-"); ok && versionName.MatchString(suffix) {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
			continue
		}
		if !versionName.MatchString(name) {
			continue
		}
		marker := filepath.Join(path, versionMarker)
		stat, err := os.Lstat(marker)
		if err != nil || !stat.Mode().IsRegular() || stat.Size() != int64(len(name)) {
			continue
		}
		data, err := os.ReadFile(marker)
		if err != nil || string(data) != name {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		history = append(history, info)
	}
	slices.SortFunc(history, func(a, b os.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for _, old := range history[min(1, len(history)):] {
		if err := os.RemoveAll(filepath.Join(root, old.Name())); err != nil {
			return err
		}
	}
	return nil
}
