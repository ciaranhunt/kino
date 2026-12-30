package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testAuto(t *testing.T) worker {
	t.Helper()
	return worker{dir: t.TempDir(), cache: t.TempDir(), interval: time.Hour, sync: func(config options) error {
		if err := os.Mkdir(config.stage, 0700); err != nil {
			return err
		}
		data, err := json.Marshal(metadata{Title: "Example", Year: 2025, Kind: "movie"})
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(config.stage, testID+".json"), data, 0600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(config.stage, testID+".poster"), []byte("complete"), 0600)
	}}
}

func testBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkAutoStatus(t *testing.T, w worker, state string) {
	t.Helper()
	path := filepath.Join(w.dir, "status.json")
	data := testBytes(t, path)
	var status syncStatus
	var fields map[string]string
	if json.Unmarshal(data, &fields) != nil || len(fields) != 4 || json.Unmarshal(data, &status) != nil || status.State != state || status.Message == "" || strings.Contains(string(data), "private-test-key") {
		t.Fatalf("invalid %s status: %s", state, data)
	}
	if _, err := time.Parse(time.RFC3339, status.StartedAt); err != nil {
		t.Fatal(err)
	}
	if state == "running" {
		if status.FinishedAt != "" {
			t.Fatal("running job already finished")
		}
	} else if _, err := time.Parse(time.RFC3339, status.FinishedAt); err != nil {
		t.Fatal(err)
	}
	if stat, err := os.Stat(path); err != nil || stat.Mode().Perm() != 0600 {
		t.Fatal("status must be private")
	}
}

func makeAutoRequest(t *testing.T, w worker) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(w.dir, "request"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func waitRequestRemoved(t *testing.T, w worker) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		pending, err := w.requested()
		if err != nil || time.Now().After(deadline) {
			t.Fatal("request not consumed", err)
		}
		if !pending {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAutoStartupManualAndExclusive(t *testing.T) {
	w := testAuto(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 3)
	resume := make(chan struct{}, 3)
	build := w.sync
	w.sync = func(config options) error {
		started <- struct{}{}
		select {
		case <-resume:
			return build(config)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	done := make(chan error, 1)
	go func() { done <- w.run(ctx) }()
	waitForStart := func() {
		t.Helper()
		select {
		case <-started:
		case err := <-done:
			t.Fatal(err)
		case <-time.After(4 * time.Second):
			t.Fatal("worker did not start")
		}
		checkAutoStatus(t, w, "running")
	}
	waitForStart()
	makeAutoRequest(t, w)
	for _, other := range []worker{w, {dir: t.TempDir(), cache: w.cache, interval: time.Hour, sync: build}} {
		if err := other.run(ctx); err == nil {
			t.Fatal("second worker obtained lock")
		}
	}
	if pending, err := w.requested(); err != nil || !pending {
		t.Fatal("request removed while running")
	}
	resume <- struct{}{}
	waitRequestRemoved(t, w)
	checkAutoStatus(t, w, "success")
	select {
	case <-started:
		t.Fatal("request during startup caused a second sync")
	case <-time.After(1100 * time.Millisecond):
	}
	makeAutoRequest(t, w)
	waitForStart()
	if pending, err := w.requested(); err != nil || !pending {
		t.Fatal("manual request missing")
	}
	resume <- struct{}{}
	waitRequestRemoved(t, w)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	checkAutoStatus(t, w, "success")
}

func TestAutoScheduleAndRecovery(t *testing.T) {
	w := testAuto(t)
	w.interval = 20 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	makeAutoRequest(t, w)
	if err := w.writeStatus(syncStatus{State: "running"}); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(w.cache, ".kino-stage-v-"+strings.Repeat("1", 32))
	if err := os.Mkdir(stale, 0700); err != nil {
		t.Fatal(err)
	}
	build := w.sync
	var runs int
	w.sync = func(config options) error {
		runs++
		if runs == 2 {
			cancel()
		}
		return build(config)
	}
	if err := w.run(ctx); err != nil || runs != 2 {
		t.Fatal(runs, err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("abandoned stage remains")
	}
	if pending, err := w.requested(); err != nil || pending {
		t.Fatal("stale request remains")
	}
	checkAutoStatus(t, w, "success")
}

func TestAutoPublicationAndFailure(t *testing.T) {
	w := testAuto(t)
	flat := filepath.Join(w.cache, "flat.poster")
	if err := os.WriteFile(flat, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	unmanaged := filepath.Join(w.cache, "v-"+strings.Repeat("a", 32))
	if err := os.Mkdir(unmanaged, 0700); err != nil {
		t.Fatal(err)
	}
	pointer := filepath.Join(w.cache, "current")
	previous := w.cache
	build := w.sync
	w.sync = func(config options) error {
		if config.previous != previous || !config.refresh || config.images == nil {
			t.Fatal("incorrect previous cache or refresh mode")
		}
		return build(config)
	}
	for range 6 {
		if err := w.runOnce(); err != nil {
			t.Fatal(err)
		}
		checkAutoStatus(t, w, "success")
		name := string(testBytes(t, pointer))
		if !versionName.MatchString(name) || name == filepath.Base(previous) {
			t.Fatal("invalid or reused version", name)
		}
		previous = filepath.Join(w.cache, name)
		for path, mode := range map[string]os.FileMode{previous: 0700, pointer: 0600, filepath.Join(previous, testID+".poster"): 0600} {
			stat, err := os.Stat(path)
			if err != nil || stat.Mode().Perm() != mode {
				t.Fatal(path, err)
			}
		}
	}
	entries, err := os.ReadDir(w.cache)
	if err != nil || len(entries) != 6 {
		t.Fatal("expected three worker versions, legacy file, unmanaged version and pointer", entries, err)
	}
	makeAutoRequest(t, w)
	w.sync = func(config options) error {
		if err := build(config); err != nil {
			return err
		}
		return errors.New("private-test-key")
	}
	if err := w.runOnce(); err != nil {
		t.Fatal(err)
	}
	checkAutoStatus(t, w, "failed")
	if string(testBytes(t, pointer)) != filepath.Base(previous) || string(testBytes(t, flat)) != "legacy" || string(testBytes(t, filepath.Join(previous, testID+".poster"))) != "complete" {
		t.Fatal("failure changed live cache")
	}
	if pending, err := w.requested(); err != nil || pending {
		t.Fatal("failed request was not consumed")
	}
	if _, err := os.Stat(unmanaged); err != nil {
		t.Fatal(err)
	}
	if stages, _ := filepath.Glob(filepath.Join(w.cache, ".kino-stage-*")); len(stages) != 0 {
		t.Fatal("staging debris", stages)
	}
}

func TestAutoRejectsUnsafePointer(t *testing.T) {
	w := testAuto(t)
	pointer := filepath.Join(w.cache, "current")
	if err := os.Symlink(t.TempDir(), filepath.Join(w.cache, "v-"+strings.Repeat("b", 32))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside", "v-" + strings.Repeat("b", 32), "v-" + strings.Repeat("c", 32)} {
		if err := os.WriteFile(pointer, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if err := w.runOnce(); err != nil {
			t.Fatal(err)
		}
		checkAutoStatus(t, w, "failed")
		if string(testBytes(t, pointer)) != name {
			t.Fatal("replaced unsafe pointer")
		}
	}
}

func TestAutoRefreshesSameImageURL(t *testing.T) {
	for _, tool := range []string{"convert", "montage"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("requires ImageMagick")
		}
	}
	w := testAuto(t)
	w.config.database = filepath.Join(t.TempDir(), "kino.sqlite")
	db, err := sql.Open("sqlite", w.config.database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`PRAGMA journal_mode=WAL;
 CREATE TABLE libraries(id,root_path);
 CREATE TABLE media_items(id,library_id,parent_id,kind,title,year,season_number,episode_number);
 CREATE TABLE media_files(media_item_id,relative_path);
 INSERT INTO libraries VALUES('k_abcdefghijklmnopqrstuvwxyz','/media/movies');
 INSERT INTO media_items VALUES('k_aaaaaaaaaaaaaaaaaaaaaaaaaa','k_abcdefghijklmnopqrstuvwxyz',NULL,'movie','Example',2025,NULL,NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	api, err := newClient("https://example.invalid", "private-test-key")
	if err != nil {
		t.Fatal(err)
	}
	var downloads atomic.Int32
	api.http.Transport = transport(func(request *http.Request) (*http.Response, error) {
		response := &http.Response{StatusCode: 200}
		if request.URL.Hostname() == "example.invalid" {
			match := strings.TrimSuffix(candidate, "}") + `,"poster_path":"https://image.tmdb.org/t/p/original/test.jpg"}`
			response.Body = io.NopCloser(strings.NewReader(`{"success":true,"data":{"media_info":` + match + `}}`))
			return response, nil
		}
		if request.Header.Get("X-API-KEY") != "" || request.URL.Hostname() != "image.tmdb.org" {
			t.Error("unsafe image request")
		}
		img := image.NewGray(image.Rect(0, 0, 2, 2))
		img.SetGray(0, 0, color.Gray{Y: uint8(downloads.Add(1) * 100)})
		var data bytes.Buffer
		if err := jpeg.Encode(&data, img, nil); err != nil {
			return nil, err
		}
		response.Body = io.NopCloser(&data)
		return response, nil
	})
	w.sync = api.run
	var first []byte
	for range 2 {
		if err := w.runOnce(); err != nil {
			t.Fatal(err)
		}
		checkAutoStatus(t, w, "success")
		active, err := currentCache(w.cache)
		if err != nil {
			t.Fatal(err)
		}
		poster := testBytes(t, filepath.Join(active, testID+".poster"))
		if !validJPEG(poster) || bytes.Equal(first, poster) {
			t.Fatal("poster was not refreshed")
		}
		first = poster
	}
	if downloads.Load() != 2 {
		t.Fatal(downloads.Load())
	}
}
