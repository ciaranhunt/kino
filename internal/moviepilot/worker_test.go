package moviepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino/internal/autosync"
)

func TestPrivateTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("private-test-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if value, err := readToken(path); err != nil || value != "private-test-key" {
		t.Fatal("failed to read private token")
	}
	if err := os.Symlink(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	if _, err := readToken(path + ".link"); err == nil {
		t.Fatal("accepted symlink")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readToken(path); err == nil {
		t.Fatal("accepted public file")
	}
}

func TestWorkerLostLockKeepsPrevious(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "legacy")
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	config := options{database: filepath.Join(root, "kino.sqlite"), previous: legacy, images: &artwork{}}
	db, err := sql.Open("sqlite", config.database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE libraries(id,root_path);
 CREATE TABLE media_items(id,library_id,parent_id,kind,title,year);
 CREATE TABLE media_files(media_item_id,relative_path);
 INSERT INTO libraries VALUES('k_abcdefghijklmnopqrstuvwxyz','/media/movies');
 INSERT INTO media_items VALUES('k_aaaaaaaaaaaaaaaaaaaaaaaaaa','k_abcdefghijklmnopqrstuvwxyz',NULL,'movie','Example',2025);`)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"kind":"movie","title":"Example","year":2025,"media_source":"douban","media_id":"12","match_method":"override"}`)
	if err := os.WriteFile(filepath.Join(legacy, testID+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	api := fixture(t)
	for _, path := range []string{"", filepath.Join(root, "missing"), filepath.Join(root, "empty")} {
		if filepath.Base(path) == "empty" {
			if err := os.WriteFile(path, []byte(`{}`), 0600); err != nil {
				t.Fatal(err)
			}
		}
		config.overrides = path
		ctx, stop := context.WithCancel(t.Context())
		err := autosync.Watch(ctx, root, time.Hour, func(stage, previous string) error {
			stop()
			config.stage = stage
			return api.run(config)
		})
		stop()
		if err != nil {
			t.Fatal(err)
		}
		status, err := autosync.Read(root)
		if err != nil || status.State != "failed" || autosync.Current(root, legacy) != legacy {
			t.Fatal(status, err)
		}
		statusPath := filepath.Join(root, "status.json")
		stat, err := os.Stat(statusPath)
		if err != nil || stat.Mode().Perm() != 0600 {
			t.Fatal("unsafe status permissions", err)
		}
		data, err := os.ReadFile(statusPath)
		var fields map[string]string
		if err != nil || json.Unmarshal(data, &fields) != nil || len(fields) != 5 || strings.Contains(string(data), api.token) {
			t.Fatal("invalid status", err)
		}
	}
}
