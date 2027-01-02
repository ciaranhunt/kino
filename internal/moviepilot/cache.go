package moviepilot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const sourceFile = ".kino-sources.json"

// Each image has its own source fingerprint. The previous map is immutable
// during a run, while workers record the files expected in the new version.
type artwork struct {
	previous map[string]string
	mu       sync.Mutex
	current  map[string]string
}

func readOverrides(path string) ([]byte, error) {
	stat, err := os.Lstat(path)
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 {
		return nil, errors.New("overrides must be private regular file")
	}
	return os.ReadFile(path)
}

// A scan or an administrator edit can race with a long download. Reject the
// staged version if its inputs have changed since matching started.
func checkInputs(ctx context.Context, db *sql.DB, items []*entry, overrides string, lockData []byte) error {
	current, err := catalog(ctx, db)
	if err != nil || len(current) != len(items) {
		return errors.New("catalog changed during sync")
	}
	for i, row := range current {
		old := items[i]
		if row.item != old.item || row.root != old.root || row.relative != old.relative {
			return errors.New("catalog changed during sync")
		}
	}
	if overrides != "" {
		data, err := readOverrides(overrides)
		if err != nil || !bytes.Equal(lockData, data) {
			return errors.New("overrides changed during sync")
		}
	}
	return nil
}

func checkPrevious(dir string, locks map[string]override) (*artwork, error) {
	images := &artwork{current: make(map[string]string)}
	if dir == "" {
		return images, nil
	}
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return images, nil
	}
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		name := file.Name()
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || (!kinoID.MatchString(id) && name != sourceFile) {
			continue
		}
		info, err := file.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 128<<10 && name != sourceFile {
			return nil, errors.New("unsafe previous metadata")
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if name == sourceFile {
			if err := json.Unmarshal(data, &images.previous); err != nil || images.previous == nil {
				return nil, errors.New("invalid image source manifest")
			}
			continue
		}
		var record metadata
		if err := json.Unmarshal(data, &record); err != nil || record.Method == "" {
			return nil, errors.New("invalid previous metadata")
		}
		if record.Method == "override" {
			lock, ok := locks[id]
			if !ok || lock.Source != record.Provider || lock.ID != record.ID || lock.Title != record.Title || lock.Kind != record.Kind || lock.Year != record.Year {
				return nil, errors.New("previous manual lock missing or changed")
			}
		}
	}
	return images, nil
}

func (config options) artworkSource(previous, name, address string) string {
	if config.images == nil {
		return previous
	}
	images := config.images
	fingerprint := images.previous[name]
	if address != "" {
		fingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte(address)))
		if images.previous[name] != fingerprint {
			previous = ""
		}
	}
	images.mu.Lock()
	images.current[name] = fingerprint
	images.mu.Unlock()
	return previous
}

func (images *artwork) validate(ctx context.Context, stage string, items []*entry, libraries map[string][]string) error {
	manifest, err := json.Marshal(images.current)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, sourceFile), manifest, 0600); err != nil {
		return err
	}
	expected := map[string][]byte{sourceFile: manifest}
	for name := range images.current {
		expected[name] = nil
	}
	for library := range libraries {
		expected[library+".poster"] = nil
	}
	for _, row := range items {
		if _, ok := images.current[row.ID+".poster"]; !ok {
			return errors.New("missing poster")
		}
		data, err := json.Marshal(row.record)
		if err != nil || len(data) > 128<<10 {
			return errors.New("invalid metadata")
		}
		expected[row.ID+".json"] = data
	}
	files, err := os.ReadDir(stage)
	if err != nil || len(files) != len(expected) {
		return errors.New("incomplete staged cache")
	}
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := file.Name()
		want, ok := expected[name]
		info, err := file.Info()
		if !ok || err != nil || !info.Mode().IsRegular() || want == nil && info.Size() > 20<<20 {
			return errors.New("unexpected staged file")
		}
		data, err := os.ReadFile(filepath.Join(stage, name))
		if err != nil || (want != nil && !bytes.Equal(data, want)) || (want == nil && !validJPEG(data)) {
			return errors.New("invalid staged file")
		}
	}
	return nil
}
