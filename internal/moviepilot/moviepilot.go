package moviepilot

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type client struct {
	ctx         context.Context
	base, token string
	http        *http.Client
}

func newClient(ctx context.Context, address, token string) (*client, error) {
	endpoint, err := url.Parse(address)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || strings.Trim(endpoint.Path, "/") != "" || strings.TrimSpace(token) == "" {
		return nil, errors.New("set MOVIEPILOT_URL (HTTPS or loopback HTTP origin) and a private token file")
	}
	local := net.ParseIP(endpoint.Hostname()).IsLoopback() || endpoint.Hostname() == "localhost"
	if endpoint.Scheme != "https" && !(endpoint.Scheme == "http" && local) {
		return nil, errors.New("MoviePilot requires HTTPS outside loopback")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &client{ctx, strings.TrimRight(address, "/") + "/api/v1/", token, &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (api *client) get(route string, query url.Values, output any) error {
	if !metadataRoute.MatchString(route) {
		return errors.New("unsupported MoviePilot route")
	}
	request, err := http.NewRequestWithContext(api.ctx, http.MethodGet, api.base+route+"?"+query.Encode(), nil)
	if err != nil {
		return errors.New("invalid MoviePilot request")
	}
	request.Header.Set("X-API-KEY", api.token)
	response, err := api.http.Do(request)
	if err != nil {
		return errors.New("MoviePilot transport failed")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("MoviePilot HTTP %d", response.StatusCode)
	}
	var result struct {
		Success bool
		Data    json.RawMessage
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20+1))
	if err != nil || len(body) > 4<<20 || json.Unmarshal(body, &result) != nil || !result.Success || json.Unmarshal(result.Data, output) != nil {
		return errors.New("invalid or unsuccessful MoviePilot response")
	}
	return nil
}

var metadataRoute = regexp.MustCompile(`^(media/(recognize2|search|[0-9]+|tt[0-9]+)|tmdb/[0-9]+/[0-9]+)$`)

type item struct {
	ID, Library, Kind, Title string
	Year                     int
}
type override struct {
	Title, Kind     string
	Year            int
	Source          string `json:"media_source"`
	ID              string `json:"media_id"`
	Expected        string `json:"expected_title"`
	Season, Episode *int
}
type info struct {
	ID                    identifier `json:"media_id"`
	Source                string     `json:"media_source"`
	Title, Type, Overview string
	Year                  json.Number
	Original              string      `json:"original_title"`
	English               string      `json:"en_title"`
	Poster                string      `json:"poster_path"`
	Backdrop              string      `json:"backdrop_path"`
	TMDB                  json.Number `json:"tmdb_id"`
	Douban                json.Number `json:"douban_id"`
	TVDB                  json.Number `json:"tvdb_id"`
	IMDB                  string      `json:"imdb_id"`
	Seasons               map[string][]int
}

var providers = []string{"themoviedb", "douban", "imdb"}
var numeric = regexp.MustCompile(`^[1-9][0-9]*$`)
var imdb = regexp.MustCompile(`^tt[0-9]+$`)
var segment = regexp.MustCompile(` · 分段 [A-Z]$`)

func valid(source, id string) bool {
	return (source == "imdb" && imdb.MatchString(id)) || ((source == "themoviedb" || source == "douban") && numeric.MatchString(id))
}

func parseNFO(reader io.Reader) (map[string]string, error) {
	var document struct {
		Fields []struct {
			XMLName xml.Name
			Type    string `xml:"type,attr"`
			Text    string `xml:",chardata"`
		} `xml:",any"`
	}
	if xml.NewDecoder(io.LimitReader(reader, 1<<20)).Decode(&document) != nil {
		return nil, nil
	}
	ids := map[string]string{}
	for _, field := range document.Fields {
		name := field.XMLName.Local
		if name == "uniqueid" {
			name = field.Type + "id"
		}
		source := map[string]string{"tmdbid": "themoviedb", "doubanid": "douban", "imdbid": "imdb"}[name]
		value := strings.TrimSpace(field.Text)
		if !valid(source, value) {
			continue
		}
		if previous := ids[source]; previous != "" && previous != value {
			return nil, errors.New("conflicting NFO provider IDs")
		}
		ids[source] = value
	}
	return ids, nil
}

func localIDs(views, root, relative, kind string) (map[string]string, error) {
	if views == "" || relative == "" || (root != "/media/movies" && root != "/media/series") {
		return nil, nil
	}
	if !filepath.IsLocal(relative) {
		return nil, errors.New("invalid video path")
	}
	directory, err := os.OpenRoot(filepath.Join(views, filepath.Base(root)))
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	parent := filepath.Dir(relative)
	paths := []string{strings.TrimSuffix(relative, filepath.Ext(relative)) + ".nfo", filepath.Join(parent, "movie.nfo")}
	if kind == "series" {
		paths = []string{filepath.Join(parent, "tvshow.nfo"), filepath.Join(parent, "..", "tvshow.nfo")}
	}
	for _, path := range paths {
		if !filepath.IsLocal(path) {
			continue
		}
		stat, err := directory.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !stat.Mode().IsRegular() || stat.Size() > 1<<20 {
			continue
		}
		file, err := directory.Open(path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return parseNFO(file)
	}
	return nil, nil
}

func normalize(title string) string {
	return strings.Map(func(char rune) rune {
		if unicode.IsLetter(char) || unicode.IsNumber(char) {
			return unicode.ToLower(char)
		}
		return -1
	}, title)
}

func (api *client) recognize(row item, ids map[string]string, lock *override) (info, string, error) {
	kind := map[string]string{"movie": "电影", "series": "电视剧"}[row.Kind]
	year := strconv.Itoa(row.Year)
	query := segment.ReplaceAllString(row.Title, "")
	conflict := errors.New("MoviePilot match missing, ambiguous or inconsistent")
	if row.Year <= 0 || kind == "" || normalize(query) == "" {
		return info{}, "", conflict
	}
	detail := func(source, id string) (info, error) {
		var record info
		if !valid(source, id) {
			return record, conflict
		}
		err := api.get("media/"+id, url.Values{"media_source": {source}, "type_name": {kind}}, &record)
		if err == nil && record.ID != "" && (string(record.ID) != id || record.Source != source || record.Type != kind || string(record.Year) != year) {
			err = conflict
		}
		return record, err
	}
	if lock != nil {
		if lock.Title != row.Title || lock.Year != row.Year || lock.Kind != row.Kind || lock.Expected == "" || (lock.Season == nil) != (lock.Episode == nil) {
			return info{}, "", conflict
		}
		record, err := detail(lock.Source, lock.ID)
		if err != nil {
			return info{}, "", err
		}
		if record.ID == "" || (record.Title != lock.Expected && record.Original != lock.Expected) || (lock.Season != nil && !slices.Contains(record.Seasons[strconv.Itoa(*lock.Season)], *lock.Episode)) {
			return info{}, "", conflict
		}
		return record, "override", nil
	}
	for _, source := range providers {
		if id := ids[source]; id != "" {
			record, err := detail(source, id)
			if err != nil {
				return info{}, "", err
			}
			if record.ID != "" {
				return record, "nfo", nil
			}
		}
	}
	matches := func(record info) bool {
		return valid(record.Source, string(record.ID)) && record.Type == kind && string(record.Year) == year && slices.Contains([]string{normalize(record.Title), normalize(record.Original), normalize(record.English)}, normalize(query))
	}
	title := query + " " + year
	if row.Kind == "series" {
		title += " S01E01"
	}
	var result struct {
		Record info `json:"media_info"`
	}
	if err := api.get("media/recognize2", url.Values{"title": {title}}, &result); err != nil {
		return info{}, "", err
	}
	if matches(result.Record) {
		return result.Record, "title", nil
	}
	var options []info
	if err := api.get("media/search", url.Values{"title": {query}, "count": {"100"}}, &options); err != nil {
		return info{}, "", err
	}
	var chosen info
	for _, option := range options {
		if !matches(option) {
			continue
		}
		if chosen.Source == option.Source {
			return info{}, "", conflict
		}
		if chosen.Source == "" {
			chosen = option
		}
	}
	record, err := detail(chosen.Source, string(chosen.ID))
	if err != nil {
		return info{}, "", err
	}
	if !matches(record) {
		return info{}, "", conflict
	}
	return record, "title", nil
}
