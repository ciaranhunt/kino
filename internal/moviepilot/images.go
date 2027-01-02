package moviepilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type identifier string

func (id *identifier) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, (*string)(id))
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return err
	}
	*id = identifier(number)
	return nil
}

var allowedImage = regexp.MustCompile(`^https://(image\.tmdb\.org/t/p/original/[\w-]+\.(jpg|png)|[a-z0-9-]+\.doubanio\.com/view/photo/(large|l|m_ratio_poster)/public/p[0-9]+\.(jpg|webp)(\?[^\s#]*)?)$`)
var stillPath = regexp.MustCompile(`^/[\w-]+\.(jpg|png)$`)

type still struct {
	Season  *int   `json:"season_number"`
	Episode *int   `json:"episode_number"`
	Path    string `json:"still_path"`
}

func (api *client) stills(provider string, season int) (map[int]string, error) {
	var rows []still
	if err := api.get(fmt.Sprintf("tmdb/%s/%d", provider, season), nil, &rows); err != nil {
		return nil, err
	}
	paths := map[int]string{}
	for _, row := range rows {
		if row.Season == nil || *row.Season != season || row.Episode == nil || !stillPath.MatchString(row.Path) {
			continue
		}
		number := *row.Episode
		if _, exists := paths[number]; exists {
			paths[number] = ""
		} else {
			paths[number] = "https://image.tmdb.org/t/p/original" + row.Path
		}
	}
	return paths, nil
}

func validJPEG(data []byte) bool {
	if len(data) > 20<<20 {
		return false
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width > 1920 || config.Height > 1920 {
		return false
	}
	_, err = jpeg.Decode(bytes.NewReader(data))
	return err == nil
}

func imageCommand(parent context.Context, input []byte, command string, args ...string) []byte {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	process := exec.CommandContext(ctx, command, args...)
	process.Env = []string{"PATH=" + os.Getenv("PATH"), "MAGICK_THREAD_LIMIT=1"}
	process.Stdin = bytes.NewReader(input)
	data, err := process.Output()
	if err != nil || !validJPEG(data) {
		return nil
	}
	return data
}

func (api *client) download(address string) []byte {
	if !allowedImage.MatchString(address) {
		return nil
	}
	request, err := http.NewRequestWithContext(api.ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil
	}
	if strings.HasSuffix(request.URL.Hostname(), ".doubanio.com") {
		request.Header.Set("Referer", "https://movie.douban.com/")
	}
	request.Header.Set("User-Agent", "Kino/1.0")
	response, err := api.http.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 20<<20+1))
	if err != nil || len(data) > 20<<20 {
		return nil
	}
	var codec string
	switch http.DetectContentType(data) {
	case "image/jpeg":
		codec = "jpeg"
	case "image/png":
		codec = "png"
	case "image/webp":
		codec = "webp"
	default:
		return nil
	}
	return imageCommand(api.ctx, data, "convert", "-limit", "area", "24MP", "-limit", "disk", "0", codec+":-", "-thumbnail", "1920x1920>", "-strip", "-quality", "90", "jpeg:-")
}

func previousImage(previous, name string) []byte {
	if !exists(previous, name) {
		return nil
	}
	file, err := os.OpenInRoot(previous, name)
	if err != nil {
		return nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 20<<20+1))
	if err != nil || !validJPEG(data) {
		return nil
	}
	return data
}

func (api *client) saveImage(stage, previous, name, address string) error {
	data := previousImage(previous, name)
	for attempt := 0; attempt < 2 && len(data) == 0 && address != ""; attempt++ {
		data = api.download(address)
	}
	if len(data) == 0 {
		return errors.New("missing or invalid image")
	}
	return os.WriteFile(filepath.Join(stage, name), data, 0600)
}

func cover(ctx context.Context, stage, library string, ids []string) error {
	tiles := make([]string, 3)
	for index := range tiles {
		tiles[index] = filepath.Join(stage, ids[index%len(ids)]+".poster")
	}
	data := imageCommand(ctx, nil, "montage", append(tiles, "-tile", "3x1", "-geometry", "320x540+0+0", "-background", "#10151d", "-strip", "jpeg:-")...)
	if len(data) == 0 {
		return errors.New("library cover failed")
	}
	return os.WriteFile(filepath.Join(stage, library+".poster"), data, 0600)
}
