package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const testID = "k_aaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestPreviousOverrides(t *testing.T) {
	dir := t.TempDir()
	lock := override{Title: "Example", Kind: "movie", Year: 2025, Source: "douban", ID: "12", Expected: "Example"}
	old := metadata{Title: lock.Title, Kind: lock.Kind, Year: lock.Year, Provider: lock.Source, ID: lock.ID, Method: "override"}
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, testID+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	changed := lock
	changed.ID = "13"
	for _, locks := range []map[string]override{nil, {}, {testID: changed}} {
		if _, err := checkPrevious(dir, locks); err == nil {
			t.Fatal("lost or changed lock accepted")
		}
	}
	if _, err := checkPrevious(dir, map[string]override{testID: lock}); err != nil {
		t.Fatal(err)
	}
}

func TestWatchImageRefreshAndValidation(t *testing.T) {
	for _, command := range []string{"convert", "montage"} {
		if _, err := exec.LookPath(command); err != nil {
			t.Skip(err)
		}
	}
	root := t.TempDir()
	config := options{database: filepath.Join(root, "kino.sqlite"), images: &artwork{}}
	db, err := sql.Open("sqlite", config.database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE libraries(id,root_path);
 CREATE TABLE media_items(id,library_id,parent_id,kind,title,year,season_number,episode_number);
 CREATE TABLE media_files(media_item_id,relative_path);
 INSERT INTO libraries VALUES('k_abcdefghijklmnopqrstuvwxyz','/media/series');
 INSERT INTO media_items VALUES
 ('k_aaaaaaaaaaaaaaaaaaaaaaaaaa','k_abcdefghijklmnopqrstuvwxyz',NULL,'series','Example',2025,NULL,NULL),
 ('k_bbbbbbbbbbbbbbbbbbbbbbbbbb','k_abcdefghijklmnopqrstuvwxyz','k_aaaaaaaaaaaaaaaaaaaaaaaaaa','season','Season',2025,1,NULL),
 ('k_cccccccccccccccccccccccccc','k_abcdefghijklmnopqrstuvwxyz','k_bbbbbbbbbbbbbbbbbbbbbbbbbb','episode','Episode',2025,1,1);`)
	if err != nil {
		t.Fatal(err)
	}
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewGray(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	api := fixture(t)
	var mu sync.Mutex
	var downloads []string
	poster, backdrop, still := "poster", "backdrop", "still"
	api.http.Transport = transport(func(request *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		var body []byte
		switch request.URL.Path {
		case "/api/v1/media/recognize2":
			body = fmt.Appendf(nil, `{"success":true,"data":{"media_info":{"type":"电视剧","year":"2025","title":"Example","media_source":"themoviedb","media_id":"12","tmdb_id":12,"poster_path":"https://image.tmdb.org/t/p/original/%s.jpg","backdrop_path":"https://image.tmdb.org/t/p/original/%s.jpg"}}}`, poster, backdrop)
		case "/api/v1/tmdb/12/1":
			body = fmt.Appendf(nil, `{"success":true,"data":[{"season_number":1,"episode_number":1,"still_path":"/%s.jpg"}]}`, still)
		default:
			downloads = append(downloads, filepath.Base(request.URL.Path))
			body = jpegData.Bytes()
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	run := func(name string, count int, changed string) {
		t.Helper()
		config.stage = filepath.Join(root, name)
		downloads = nil
		if err := api.run(config); err != nil {
			t.Fatal(err)
		}
		if len(downloads) != count || count == 1 && downloads[0] != changed {
			t.Fatal(name, downloads)
		}
		manifest, err := os.ReadFile(filepath.Join(config.stage, sourceFile))
		if err != nil || strings.Contains(string(manifest), "https:") {
			t.Fatal("invalid source manifest", err)
		}
		config.previous = config.stage
	}
	run("first", 3, "")
	if err := os.Remove(filepath.Join(config.previous, sourceFile)); err != nil {
		t.Fatal(err)
	}
	run("upgrade", 3, "")
	run("unchanged", 0, "")
	poster = "new-poster"
	run("poster", 1, "new-poster.jpg")
	backdrop = "new-backdrop"
	run("backdrop", 1, "new-backdrop.jpg")
	still = "new-still"
	run("still", 1, "new-still.jpg")
	if err := os.WriteFile(filepath.Join(config.previous, testID+".poster"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	run("repair", 1, "new-poster.jpg")
	config.overrides = filepath.Join(root, "locks.json")
	if err := os.WriteFile(config.overrides, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	config.stage = filepath.Join(root, "changed-lock")
	original := api.http.Transport
	var removed sync.Once
	var removeErr error
	api.http.Transport = transport(func(request *http.Request) (*http.Response, error) {
		removed.Do(func() { removeErr = os.Remove(config.overrides) })
		if removeErr != nil {
			return nil, removeErr
		}
		return original.RoundTrip(request)
	})
	if err := api.run(config); err == nil || !strings.Contains(err.Error(), "overrides changed") {
		t.Fatal("accepted removed lock file", err)
	}
}

func TestRejectIncompleteStage(t *testing.T) {
	stage := t.TempDir()
	row := &entry{item: item{ID: testID}, record: metadata{Title: "Example"}}
	images := &artwork{current: map[string]string{testID + ".poster": "hash"}}
	data, err := json.Marshal(row.record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, testID+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := images.validate(stage, []*entry{row}, nil); err == nil {
		t.Fatal("missing poster accepted")
	}
	if err := os.WriteFile(filepath.Join(stage, testID+".poster"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := images.validate(stage, []*entry{row}, nil); err == nil {
		t.Fatal("invalid JPEG accepted")
	}
}
