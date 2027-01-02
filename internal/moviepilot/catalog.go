package moviepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

var kinoID = regexp.MustCompile(`^k_[a-z2-7]{26}$`)

type metadata struct {
	Title    string            `json:"title"`
	Year     int               `json:"year"`
	Kind     string            `json:"kind"`
	Source   string            `json:"source"`
	Provider string            `json:"media_source"`
	ID       string            `json:"media_id"`
	Method   string            `json:"match_method"`
	Matched  string            `json:"matched_title"`
	Original string            `json:"original_title"`
	Overview string            `json:"overview"`
	IDs      map[string]string `json:"provider_ids"`
}

func (record metadata) reusable(previous, id string) bool {
	if previous == "" {
		return false
	}
	file, err := os.OpenInRoot(previous, id+".json")
	if err != nil {
		return false
	}
	defer file.Close()
	var old metadata
	return json.NewDecoder(file).Decode(&old) == nil && old.Source == record.Source && old.Provider == record.Provider && old.ID == record.ID && old.Title == record.Title && old.Year == record.Year && old.Kind == record.Kind && old.IDs["tmdb"] == record.IDs["tmdb"]
}

type options struct {
	database, stage, views, overrides, previous string
	images                                      *artwork
}

type entry struct {
	item
	root, relative string
	record         metadata
	previous       string
}

func catalog(ctx context.Context, db *sql.DB) ([]*entry, error) {
	rows, err := db.QueryContext(ctx, `WITH paths AS (
 SELECT coalesce(s.parent_id,m.id) AS top,min(f.relative_path) AS video
 FROM media_files f JOIN media_items m ON f.media_item_id=m.id LEFT JOIN media_items s ON m.parent_id=s.id GROUP BY 1)
 SELECT t.id,t.library_id,t.kind,t.title,coalesce(t.year,0),l.root_path,coalesce(paths.video,'')
 FROM media_items t JOIN libraries l ON t.library_id=l.id LEFT JOIN paths ON paths.top=t.id
 WHERE t.kind IN ('movie','series') ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []*entry
	for rows.Next() {
		row := new(entry)
		if err := rows.Scan(&row.ID, &row.Library, &row.Kind, &row.Title, &row.Year, &row.root, &row.relative); err != nil {
			return nil, err
		}
		if !kinoID.MatchString(row.ID) || !kinoID.MatchString(row.Library) {
			return nil, errors.New("invalid Kino ID")
		}
		items = append(items, row)
	}
	if len(items) == 0 {
		return nil, errors.New("empty catalog")
	}
	return items, rows.Err()
}

func parallel[Value any](ctx context.Context, limit int, values []Value, work func(Value) error) error {
	jobs := make(chan Value)
	var workers sync.WaitGroup
	var first error
	var once sync.Once
	for range limit {
		workers.Go(func() {
			for value := range jobs {
				if ctx.Err() != nil {
					return
				}
				if err := work(value); err != nil {
					once.Do(func() { first = err })
				}
			}
		})
	}
send:
	for _, value := range values {
		select {
		case jobs <- value:
		case <-ctx.Done():
			break send
		}
	}
	close(jobs)
	workers.Wait()
	return errors.Join(first, ctx.Err())
}

func (api *client) run(config options) error {
	if config.database == "" || config.stage == "" {
		return errors.New("database and stage required")
	}
	path, err := filepath.Abs(config.database)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}).String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	items, err := catalog(api.ctx, db)
	if err != nil {
		return err
	}
	locks := map[string]override{}
	index := map[string]*entry{}
	for _, row := range items {
		index[row.ID] = row
	}
	var lockData []byte
	if config.overrides != "" {
		lockData, err = readOverrides(config.overrides)
		if err != nil || json.Unmarshal(lockData, &locks) != nil || locks == nil {
			return errors.New("invalid overrides")
		}
		for id := range locks {
			if index[id] == nil {
				return errors.New("unknown override")
			}
		}
	}
	config.images, err = checkPrevious(config.previous, locks)
	if err != nil {
		return err
	}
	stage, err := filepath.Abs(config.stage)
	if err != nil {
		return err
	}
	if err = os.Mkdir(stage, 0700); err != nil {
		return err
	}
	err = parallel(api.ctx, 4, items, func(row *entry) error {
		var lock *override
		var ids map[string]string
		if value, ok := locks[row.ID]; ok {
			lock = &value
		} else {
			local, err := localIDs(config.views, row.root, row.relative, row.Kind)
			if err != nil {
				return err
			}
			ids = local
		}
		match, method, err := api.recognize(row.item, ids, lock)
		if err != nil {
			return fmt.Errorf("%s: %w", row.ID, err)
		}
		overview := []rune(strings.TrimSpace(match.Overview))
		providers := map[string]string{"tmdb": string(match.TMDB), "douban": string(match.Douban), "imdb": match.IMDB, "tvdb": string(match.TVDB)}
		for key, value := range providers {
			if value == "" {
				delete(providers, key)
			}
		}
		row.record = metadata{
			Title: row.Title, Year: row.Year, Kind: row.Kind, Source: "MoviePilot",
			Provider: match.Source, ID: string(match.ID), Method: method, IDs: providers,
			Matched: match.Title, Original: match.Original, Overview: string(overview[:min(len(overview), 16000)]),
		}
		if row.record.reusable(config.previous, row.ID) {
			row.previous = config.previous
		}
		data, err := json.Marshal(row.record)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(stage, row.ID+".json"), data, 0600); err != nil {
			return err
		}
		if err = api.saveImage(stage, config.artworkSource(row.previous, row.ID+".poster", match.Poster), row.ID+".poster", match.Poster); err != nil {
			return fmt.Errorf("%s poster: %w", row.ID, err)
		}
		if match.Backdrop != "" || exists(row.previous, row.ID+".backdrop") {
			if err = api.saveImage(stage, config.artworkSource(row.previous, row.ID+".backdrop", match.Backdrop), row.ID+".backdrop", match.Backdrop); err != nil {
				return fmt.Errorf("%s backdrop: %w", row.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	libraries := map[string][]string{}
	for _, row := range items {
		libraries[row.Library] = append(libraries[row.Library], row.ID)
	}
	for library, ids := range libraries {
		if err := cover(api.ctx, stage, library, ids); err != nil {
			return err
		}
	}
	if err := api.episodes(db, index, stage, config); err != nil {
		return err
	}
	if err := config.images.validate(api.ctx, stage, items, libraries); err != nil {
		return err
	}
	return checkInputs(api.ctx, db, items, config.overrides, lockData)
}

func exists(root, name string) bool {
	if root == "" {
		return false
	}
	stat, err := os.Lstat(filepath.Join(root, name))
	return err == nil && stat.Mode().IsRegular()
}

func (api *client) episodes(db *sql.DB, index map[string]*entry, stage string, config options) error {
	rows, err := db.QueryContext(api.ctx, `SELECT e.id,p.parent_id,p.season_number,e.episode_number FROM media_items e JOIN media_items p ON p.id=e.parent_id AND p.library_id=e.library_id JOIN media_items g ON g.id=p.parent_id AND g.library_id=e.library_id WHERE e.kind='episode' AND p.kind='season' AND g.kind='series' AND e.season_number=p.season_number AND e.episode_number IS NOT NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type seasonKey struct {
		provider string
		season   int
	}
	type episode struct {
		id, previous, address string
		number                int
	}
	groups := map[seasonKey][]episode{}
	var seasons []seasonKey

	for rows.Next() {
		var series string
		var key seasonKey
		var part episode
		if err := rows.Scan(&part.id, &series, &key.season, &part.number); err != nil {
			return err
		}

		if !kinoID.MatchString(part.id) || index[series] == nil {
			return errors.New("invalid episode")
		}
		show := index[series]
		key.provider = show.record.IDs["tmdb"]
		if !numeric.MatchString(key.provider) {
			continue
		}
		part.previous = show.previous
		if groups[key] == nil {
			seasons = append(seasons, key)
		}
		groups[key] = append(groups[key], part)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var tasks []episode
	var mutex sync.Mutex
	err = parallel(api.ctx, 4, seasons, func(key seasonKey) error {
		paths, err := api.stills(key.provider, key.season)
		if err != nil {
			return err
		}
		mutex.Lock()
		defer mutex.Unlock()
		for _, part := range groups[key] {
			if part.address = paths[part.number]; part.address != "" || part.previous != "" {
				tasks = append(tasks, part)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	err = parallel(api.ctx, 8, tasks, func(part episode) error {
		name := part.id + ".poster"
		if part.address == "" {
			data := previousImage(part.previous, name)
			if data == nil {
				return nil
			}
			if err := os.WriteFile(filepath.Join(stage, name), data, 0600); err != nil {
				return fmt.Errorf("%s still: %w", part.id, err)
			}
			config.artworkSource(part.previous, name, "")
		} else if err := api.saveImage(stage, config.artworkSource(part.previous, name, part.address), name, part.address); err != nil {
			return fmt.Errorf("%s still: %w", part.id, err)
		}

		return nil
	})

	return err
}
