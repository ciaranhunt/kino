package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailedLockNeverPublishes(t *testing.T) {
	root := t.TempDir()
	config := options{database: filepath.Join(root, "kino.sqlite"), stage: filepath.Join(root, "stage"), apply: filepath.Join(root, "new"), overrides: filepath.Join(root, "locks.json")}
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
	if err := os.WriteFile(config.overrides, []byte(`{"k_aaaaaaaaaaaaaaaaaaaaaaaaaa":{"kind":"movie","title":"Example","year":2025,"media_source":"douban","media_id":"12","expected_title":"Other"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	api := fixture(t, "media/12", candidate)
	if err := api.run(config); err == nil {
		t.Fatal("accepted wrong title")
	}
	if _, err := os.Stat(config.apply); !os.IsNotExist(err) {
		t.Fatal("published a partial version")
	}
}

func fixture(t *testing.T, routes ...string) *client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-API-KEY") != "private-test-key" || strings.Contains(request.RequestURI, "private-test-key") || request.Method != "GET" {
			t.Error("invalid credentials or method")
		}
		if len(routes) < 2 || request.URL.Path != "/api/v1/"+routes[0] {
			t.Errorf("unexpected request %s", request.URL.Path)
			writer.WriteHeader(400)
			return
		}
		fmt.Fprintf(writer, `{"success":true,"data":%s}`, routes[1])
		routes = routes[2:]
	}))
	t.Cleanup(func() {
		server.Close()
		if len(routes) != 0 {
			t.Error("expected further requests")
		}
	})
	api, err := newClient(server.URL, "private-test-key")
	if err != nil {
		t.Fatal(err)
	}
	return api
}

func TestLocalProviders(t *testing.T) {
	ids, err := parseNFO(strings.NewReader(`<movie><uniqueid type="tmdb">12</uniqueid><imdbid>tt123</imdbid><doubanid>0</doubanid></movie>`))
	if err != nil || len(ids) != 2 || ids["themoviedb"] != "12" || ids["imdb"] != "tt123" {
		t.Fatal(ids, err)
	}
	if _, err = parseNFO(strings.NewReader(`<movie><tmdbid>12</tmdbid><tmdbid>13</tmdbid></movie>`)); err == nil {
		t.Fatal("conflict ignored")
	}
	if _, err = localIDs(t.TempDir(), "/media/movies", "../movie.mkv", "movie"); err == nil {
		t.Fatal("escaped view")
	}
}

const candidate = `{"type":"电影","year":"2025","title":"Example","media_source":"douban","media_id":"12"}`

func TestProviderPrecedence(t *testing.T) {
	row := item{Kind: "movie", Title: "Alias", Year: 2025}
	ids := map[string]string{"themoviedb": "99", "douban": "12"}
	api := fixture(t, "media/99", `null`, "media/12", candidate)
	record, method, err := api.recognize(row, ids, nil)
	if err != nil || method != "nfo" || record.ID != "12" {
		t.Fatal(method, err)
	}
	api = fixture(t, "media/99", candidate)
	if _, _, err = api.recognize(row, ids, nil); err == nil {
		t.Fatal("unexpected fallback on conflicting identity")
	}
}

func TestLockBeforeNFO(t *testing.T) {
	row := item{Kind: "series", Title: "时光代理人", Year: 2026}
	season, episode := 3, 4
	lock := &override{Title: row.Title, Kind: row.Kind, Year: row.Year, Source: "douban", ID: "37192944", Expected: "时光代理人 第三季", Season: &season, Episode: &episode}
	const series = `{"type":"电视剧","year":2026,"title":"时光代理人 第三季","media_source":"douban","media_id":37192944,"seasons":{"3":[4]}}`
	api := fixture(t, "media/37192944", series, "media/37192944", series, "media/37192944", `{}`)
	ids := map[string]string{"themoviedb": "314364"}
	if _, method, err := api.recognize(row, ids, lock); err != nil || method != "override" {
		t.Fatal(method, err)
	}
	episode = 5
	for _, year := range []int{2026, 2026, 2025} {
		lock.Year = year
		if _, _, err := api.recognize(row, ids, lock); err == nil {
			t.Fatal("invalid lock accepted")
		}
	}
}

func TestSearchFallback(t *testing.T) {
	row := item{Kind: "movie", Title: "Example · 分段 A", Year: 2025}
	wrong := strings.Replace(candidate, "2025", "2024", 1)
	api := fixture(t, "media/recognize2", `{"media_info":`+wrong+`}`, "media/search", `[`+candidate+`,`+candidate+`]`)
	if _, _, err := api.recognize(row, nil, nil); err == nil {
		t.Fatal("ambiguous match")
	}
	other := strings.Replace(candidate, "douban", "themoviedb", 1)
	api = fixture(t, "media/99", `{}`, "media/recognize2", `{}`, "media/search", `[`+candidate+`,`+other+`]`, "media/12", candidate)
	match, method, err := api.recognize(row, map[string]string{"themoviedb": "99"}, nil)
	if err != nil || method != "title" || match.Source != "douban" {
		t.Fatal(match, method, err)
	}
}

func TestStills(t *testing.T) {
	api := fixture(t, "tmdb/12/1", `[
 {"season_number":1,"episode_number":1,"still_path":"/one.jpg"},
 {"season_number":2,"episode_number":1,"still_path":"/two.jpg"},
 {"season_number":1,"episode_number":2,"still_path":"/a.jpg"},
 {"season_number":1,"episode_number":2,"still_path":"/b.jpg"},
 {"season_number":1,"episode_number":3,"still_path":"https://invalid/image.jpg"}]`)
	paths, err := api.stills("12", 1)
	if err != nil || paths[1] != "https://image.tmdb.org/t/p/original/one.jpg" || paths[2] != "" || paths[3] != "" {
		t.Fatal(paths, err)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (handler transport) RoundTrip(request *http.Request) (*http.Response, error) {
	return handler(request)
}

func TestCredentialBoundary(t *testing.T) {
	for _, address := range []string{"http://remote.test", "https://user@remote.test", "https://remote.test?token=x"} {
		if _, err := newClient(address, "key"); err == nil {
			t.Fatal("unsafe address")
		}
	}
	api := fixture(t)
	requests := 0
	api.http.Transport = transport(func(request *http.Request) (*http.Response, error) {
		requests++
		if request.URL.Hostname() == "image.tmdb.org" && request.Header.Get("X-API-KEY") != "" {
			t.Error("credential on CDN request")
		}
		if request.URL.Hostname() == "blocked.test" {
			t.Error("redirect followed")
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://blocked.test"}}, Body: io.NopCloser(strings.NewReader("private-test-key"))}, nil
	})
	if err := api.get("media/search", nil, new(info)); err == nil || strings.Contains(err.Error(), api.token) {
		t.Fatal("unsafe response")
	}
	api.download("https://image.tmdb.org/t/p/original/test.jpg")
	api.download("https://blocked.test/a.jpg")
	if requests != 2 {
		t.Fatal(requests)
	}
}

func TestStagingAndPublication(t *testing.T) {
	root := t.TempDir()
	stage := t.TempDir()
	destination := filepath.Join(root, "version")
	api := fixture(t)
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewGray(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "test.poster"), data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := api.saveImage(stage, root, "test.poster", ""); err != nil {
		t.Fatal(err)
	}
	if exists(destination, "test.poster") {
		t.Fatal("stage published automatically")
	}
	if err := publish(stage, destination); err != nil {
		t.Fatal(err)
	}
	if err := publish(stage, destination); err == nil {
		t.Fatal("overwrote existing cache")
	}
	if err := os.WriteFile(filepath.Join(root, "test.poster"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := api.saveImage(stage, root, "test.poster", ""); err == nil {
		t.Fatal("invalid cache accepted")
	}
	published, err := os.ReadFile(filepath.Join(destination, "test.poster"))
	if err != nil || !bytes.Equal(published, data.Bytes()) {
		t.Fatal("published version changed")
	}
}
