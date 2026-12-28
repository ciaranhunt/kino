package scanner

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var episodePattern = regexp.MustCompile("(?i)^(.*?)[ ._-]+S([0-9]{1,2})E([0-9]{1,3})(?:E([0-9]{1,3}))?(?:$|[^0-9])")
var episodeXPattern = regexp.MustCompile("(?i)^(.*?)[ ._-]+([0-9]{1,2})x([0-9]{1,3})(?:$|[ ._-])")
var episodeNamedPattern = regexp.MustCompile("(?i)^(.*?)[ ._-]+Season[ ._-]+([0-9]{1,2})[ ._-]+Episode[ ._-]+([0-9]{1,3})(?:$|[ ._-])")
var bareEpisodePatterns = []*regexp.Regexp{
	regexp.MustCompile("(?i)^S([0-9]{1,2})E([0-9]{1,3})(?:E([0-9]{1,3}))?(?:$|[ ._-])"),
	regexp.MustCompile("(?i)^([0-9]{1,2})x([0-9]{1,3})(?:$|[ ._-])"),
	regexp.MustCompile("(?i)^Season[ ._-]+([0-9]{1,2})[ ._-]+Episode[ ._-]+([0-9]{1,3})(?:$|[ ._-])"),
}
var seasonDirectoryPattern = regexp.MustCompile("(?i)^(?:season[ ._-]*[0-9]{1,2}|s[0-9]{1,2})$")
var yearPattern = regexp.MustCompile(`19[0-9]{2}|20[0-9]{2}`)
var releaseTagPattern = regexp.MustCompile(`(?i)(?:^|[ ._\-\[(])(?:2160p|1080p|720p|480p|4k|uhd|bluray|blu-ray|bdrip|web-dl|webrip|webrip|hdtv|dvdrip|remux|x264|x265|h264|h265|hevc|av1|hdr10\+?|hdr|dolby vision|dv|10bit|8bit|aac|ac3|dts)(?:$|[ ._\]\)-])`)

type ParentMetadata struct {
	Title, Overview string
	Year            int
}

type Discovered struct {
	Series, Season                                                ParentMetadata
	RelativePath, Kind, Title, SeriesTitle, Overview, ArtworkPath string
	SeasonArtworkPath, SeriesArtworkPath, ContentType, ETag       string
	Year, SeasonNumber, EpisodeNumber                             int
	SizeBytes                                                     int64
	ModifiedAt                                                    time.Time
}

func ParseVideo(path, libraryType string) (Discovered, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if !isVideoExt(ext) {
		return Discovered{}, false
	}
	base := strings.TrimSpace(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	if libraryType == "series" {
		return parseEpisode(path, base)
	}
	if looksLikeEpisode(base) {
		return Discovered{}, false
	}
	title, year := cleanTitle(base)
	if isGenericMovieName(title) {
		directoryTitle, directoryYear := movieDirectory(path)
		if directoryTitle == "" {
			return Discovered{}, false
		}
		if directoryYear == 0 {
			directoryYear = year
		}
		title, year = directoryTitle, directoryYear
	} else if year == 0 {
		if directoryTitle, directoryYear := movieDirectory(path); directoryYear > 0 && strings.EqualFold(title, directoryTitle) {
			year = directoryYear
		}
	}
	if title == "" || isGenericMovieName(title) {
		return Discovered{}, false
	}
	return Discovered{RelativePath: path, Kind: "movie", Title: title, Year: year, ContentType: contentType(ext)}, true
}
func parseEpisode(path, base string) (Discovered, bool) {
	for _, pattern := range []*regexp.Regexp{episodePattern, episodeXPattern, episodeNamedPattern} {
		match := pattern.FindStringSubmatch(base)
		if len(match) == 0 {
			continue
		}
		series, year := cleanTitle(match[1])
		if directorySeries, directoryYear := seriesDirectory(path); directorySeries != "" && year == 0 && strings.EqualFold(series, directorySeries) {
			year = directoryYear
		}
		season, _ := strconv.Atoi(match[2])
		episode, _ := strconv.Atoi(match[3])
		if series == "" {
			return Discovered{}, false
		}
		return Discovered{RelativePath: path, Kind: "episode", Title: series + " S" + pad(season) + "E" + pad(episode), SeriesTitle: series, Year: year, SeasonNumber: season, EpisodeNumber: episode, ContentType: contentType(filepath.Ext(path))}, true
	}
	for _, pattern := range bareEpisodePatterns {
		match := pattern.FindStringSubmatch(base)
		if len(match) == 0 {
			continue
		}
		series, year := seriesDirectory(path)
		if series == "" {
			return Discovered{}, false
		}
		season, _ := strconv.Atoi(match[1])
		episode, _ := strconv.Atoi(match[2])
		return Discovered{RelativePath: path, Kind: "episode", Title: series + " S" + pad(season) + "E" + pad(episode), SeriesTitle: series, Year: year, SeasonNumber: season, EpisodeNumber: episode, ContentType: contentType(filepath.Ext(path))}, true
	}
	return Discovered{}, false
}
func looksLikeEpisode(base string) bool {
	if episodePattern.MatchString(base) || episodeXPattern.MatchString(base) || episodeNamedPattern.MatchString(base) {
		return true
	}
	for _, pattern := range bareEpisodePatterns {
		if pattern.MatchString(base) {
			return true
		}
	}
	return false
}
func movieDirectory(path string) (string, int) {
	dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(path)))
	if dir == "." || dir == "/" || strings.HasPrefix(dir, "../") || dir == ".." {
		return "", 0
	}
	title, year := cleanTitle(cleanPathComponent(dir))
	if title == "" || isGenericMovieName(title) {
		return "", 0
	}
	return title, year
}
func seriesDirectory(path string) (string, int) {
	dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(path)))
	if dir == "." || dir == "/" || strings.HasPrefix(dir, "../") || dir == ".." {
		return "", 0
	}
	if isSeasonDirectoryName(cleanPathComponent(dir)) {
		dir = filepath.ToSlash(filepath.Dir(filepath.FromSlash(dir)))
		if dir == "." || dir == "/" || strings.HasPrefix(dir, "../") || dir == ".." {
			return "", 0
		}
	}
	title, year := cleanTitle(cleanPathComponent(dir))
	if title == "" || isGenericSeriesName(title) {
		return "", 0
	}
	return title, year
}
func isSeasonDirectoryName(value string) bool {
	return seasonDirectoryPattern.MatchString(strings.TrimSpace(value))
}
func cleanPathComponent(path string) string {
	path = filepath.ToSlash(path)
	if index := strings.LastIndexByte(path, '/'); index >= 0 {
		return path[index+1:]
	}
	return path
}
func isGenericMovieName(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "movie", "video", "movies", "videos", "film", "films", "media":
		return true
	default:
		return false
	}
}
func isGenericSeriesName(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "show", "shows", "series", "tv", "television", "media", "videos":
		return true
	default:
		return false
	}
}
func cleanTitle(value string) (string, int) {
	value, year := removeReleaseYear(value)
	value = strings.NewReplacer("_", " ", ".", " ", "[", " ", "]", " ", "(", " ", ")", " ").Replace(value)
	if index := releaseTagPattern.FindStringIndex(value); index != nil {
		value = value[:index[0]]
	}
	value = strings.Join(strings.Fields(value), " ")
	value = strings.Trim(value, " -")
	return value, year
}
func removeReleaseYear(value string) (string, int) {
	matches := yearPattern.FindAllStringIndex(value, -1)
	for index := len(matches) - 1; index >= 0; index-- {
		start, end := matches[index][0], matches[index][1]
		if start > 0 && !isYearBoundary(value[start-1]) {
			continue
		}
		if end < len(value) && !isYearBoundary(value[end]) {
			continue
		}
		year, _ := strconv.Atoi(value[start:end])
		return value[:start] + " " + value[end:], year
	}
	return value, 0
}
func isYearBoundary(value byte) bool {
	switch value {
	case ' ', '.', '_', '-', '(', ')', '[', ']':
		return true
	default:
		return false
	}
}
func pad(v int) string {
	if v < 10 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}
func isVideoExt(ext string) bool {
	switch ext {
	case ".mp4", ".m4v", ".mkv", ".webm", ".mov", ".avi", ".ts":
		return true
	}
	return false
}
func contentType(ext string) string {
	switch strings.ToLower(ext) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mkv":
		return "video/x-matroska"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".ts":
		return "video/mp2t"
	case ".avi":
		return "video/x-msvideo"
	default:
		return "application/octet-stream"
	}
}
