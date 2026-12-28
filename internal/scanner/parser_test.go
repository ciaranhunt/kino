package scanner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestParseMovieAndEpisode(t *testing.T) {
	movie, ok := ParseVideo("Movies/The.Matrix.1999.mkv", "movies")
	if !ok || movie.Title != "The Matrix" || movie.Year != 1999 {
		t.Fatalf("movie=%#v ok=%v", movie, ok)
	}
	episode, ok := ParseVideo("Shows/Severance/Season 01/Severance.S01E02.mkv", "series")
	if !ok || episode.SeriesTitle != "Severance" || episode.SeasonNumber != 1 || episode.EpisodeNumber != 2 {
		t.Fatalf("episode=%#v ok=%v", episode, ok)
	}
	if _, ok := ParseVideo("readme.txt", "movies"); ok {
		t.Fatal("non-video file parsed")
	}
}

func TestParseVideoUsesConservativeDirectoryFallback(t *testing.T) {
	tests := []struct {
		name, path, libraryType, kind, title, series string
		year, season, episode                        int
		matched                                      bool
	}{
		{"movie generic filename", "The Matrix (1999)/movie.mkv", "movies", "movie", "The Matrix", "", 1999, 0, 0, true},
		{"movie generic filename preserves year", "The Matrix/movie.1999.mkv", "movies", "movie", "The Matrix", "", 1999, 0, 0, true},
		{"movie directory year", "Arrival (2016)/Arrival.mkv", "movies", "movie", "Arrival", "", 2016, 0, 0, true},
		{"series bare marker", "Severance/Season 01/S01E02.mkv", "series", "episode", "Severance S01E02", "Severance", 0, 1, 2, true},
		{"series bare x marker with year", "Dark (2017)/Season 2/02x03.mkv", "series", "episode", "Dark S02E03", "Dark", 2017, 2, 3, true},
		{"ambiguous bare marker", "S01E01.mkv", "series", "", "", "", 0, 0, 0, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, matched := ParseVideo(test.path, test.libraryType)
			if matched != test.matched {
				t.Fatalf("matched=%v, want %v (got %+v)", matched, test.matched, got)
			}
			if !matched {
				return
			}
			if got.Kind != test.kind || got.Title != test.title || got.SeriesTitle != test.series ||
				got.Year != test.year || got.SeasonNumber != test.season || got.EpisodeNumber != test.episode {
				t.Fatalf("got %+v, want %+v", got, test)
			}
		})
	}
}

type namingCase struct {
	Name        string `json:"name"`
	LibraryType string `json:"libraryType"`
	Path        string `json:"path"`
	Expected    struct {
		Matched       bool   `json:"matched"`
		Kind          string `json:"kind"`
		Title         string `json:"title"`
		Year          int    `json:"year"`
		SeriesTitle   string `json:"seriesTitle"`
		SeasonNumber  int    `json:"seasonNumber"`
		EpisodeNumber int    `json:"episodeNumber"`
	} `json:"expected"`
}

func TestNamingRegressionCorpusAccuracy(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "naming-cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []namingCase `json:"cases"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) < 30 {
		t.Fatalf("naming corpus is too small: %d cases", len(fixture.Cases))
	}

	expectedMatches := 0
	correctMatches := 0
	for _, test := range fixture.Cases {
		t.Run(test.Name, func(t *testing.T) {
			got, matched := ParseVideo(test.Path, test.LibraryType)
			if matched != test.Expected.Matched {
				t.Fatalf("matched=%v, want %v (got %+v)", matched, test.Expected.Matched, got)
			}
			if !test.Expected.Matched {
				return
			}
			if got.Kind != test.Expected.Kind || got.Title != test.Expected.Title || got.Year != test.Expected.Year ||
				got.SeriesTitle != test.Expected.SeriesTitle || got.SeasonNumber != test.Expected.SeasonNumber || got.EpisodeNumber != test.Expected.EpisodeNumber {
				t.Fatalf("got %+v, want %+v", got, test.Expected)
			}
		})
		if test.Expected.Matched {
			expectedMatches++
			got, matched := ParseVideo(test.Path, test.LibraryType)
			if matched && got.Kind == test.Expected.Kind && got.Title == test.Expected.Title && got.Year == test.Expected.Year &&
				got.SeriesTitle == test.Expected.SeriesTitle && got.SeasonNumber == test.Expected.SeasonNumber && got.EpisodeNumber == test.Expected.EpisodeNumber {
				correctMatches++
			}
		}
	}
	accuracy := float64(correctMatches) / float64(expectedMatches)
	if accuracy < 0.95 {
		t.Fatalf("naming accuracy = %.2f%% (%d/%d), want at least 95%%", accuracy*100, correctMatches, expectedMatches)
	}
	t.Logf("naming accuracy = %.2f%% (%d/%d)", accuracy*100, correctMatches, expectedMatches)
}
