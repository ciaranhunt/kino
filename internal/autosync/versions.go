package autosync

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var versionName = regexp.MustCompile(`^v-[0-9a-f]{32}$`)

const marker = ".kino-sync-version"

func publish(dir, previous string, build func(stage, previous string) error) (string, error) {
	if previous != "" {
		stat, err := os.Lstat(previous)
		if err != nil || !stat.IsDir() {
			return "", errors.New("missing or unsafe published cache")
		}
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	name := fmt.Sprintf("v-%x", id)
	work := filepath.Join(dir, ".kino-stage-"+name)
	if err := os.Mkdir(work, 0700); err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	stage := filepath.Join(work, "cache")
	if err := build(stage, previous); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stage, marker), []byte(name), 0600); err != nil {
		return "", err
	}
	destination := filepath.Join(dir, name)
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("cache version already exists")
	}
	if err := os.Rename(stage, destination); err != nil {
		return "", err
	}
	return name, nil
}

// Only remove owned versions after the pointer has committed. Keep the exact
// predecessor for readers that resolved Current before the switch.
func prune(dir, active, previous string) error {
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, file := range files {
		name := file.Name()
		path := filepath.Join(dir, name)
		if !file.IsDir() || name == active || path == previous {
			continue
		}
		if stage, ok := strings.CutPrefix(name, ".kino-stage-"); ok && versionName.MatchString(stage) {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
			continue
		}
		if active == "" || !versionName.MatchString(name) {
			continue
		}
		mark := filepath.Join(path, marker)
		stat, err := os.Lstat(mark)
		if err != nil || !stat.Mode().IsRegular() || stat.Size() != int64(len(name)) {
			continue
		}
		if data, err := os.ReadFile(mark); err == nil && string(data) == name {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		}
	}
	return nil
}
