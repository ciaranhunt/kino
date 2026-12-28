package sqlite

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"

	"kino/internal/media"
)

type MediaItem struct {
	ID                 string      `json:"id"`
	LibraryID          string      `json:"libraryId"`
	ParentID           *string     `json:"parentId"`
	Kind               string      `json:"kind"`
	Title              string      `json:"title"`
	Year               *int        `json:"year"`
	Overview           *string     `json:"overview"`
	SeasonNumber       *int        `json:"seasonNumber"`
	EpisodeNumber      *int        `json:"episodeNumber"`
	HasArtwork         bool        `json:"hasArtwork"`
	ChildrenNextCursor *string     `json:"childrenNextCursor,omitempty"`
	Children           []MediaItem `json:"children,omitempty"`
	SortTitle          string      `json:"-"`
}

type CatalogQuery struct {
	LibraryID string
	ParentID  *string
	Search    string
	Limit     int
	Cursor    string
}
type CatalogPage struct {
	Items      []MediaItem `json:"items"`
	NextCursor *string     `json:"nextCursor"`
}
type catalogCursor struct {
	SortTitle string `json:"s"`
	ID        string `json:"i"`
}
type MediaFilePath struct {
	ID           string `json:"id"`
	RelativePath string `json:"relativePath"`
}
type rowScanner interface{ Scan(dest ...any) error }

var ErrInvalidCursor = errors.New("invalid catalog cursor")

func encodeCatalogCursor(item MediaItem) (string, error) {
	data, err := json.Marshal(catalogCursor{item.SortTitle, item.ID})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}
func decodeCatalogCursor(value string) (catalogCursor, error) {
	var cursor catalogCursor
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return cursor, ErrInvalidCursor
	}
	if err := json.Unmarshal(data, &cursor); err != nil || cursor.ID == "" {
		return cursor, ErrInvalidCursor
	}
	return cursor, nil
}

func ListCatalog(ctx context.Context, db *sql.DB, query CatalogQuery) (CatalogPage, error) {
	if query.Limit < 1 {
		query.Limit = 50
	}
	if query.Limit > 100 {
		query.Limit = 100
	}
	search := NormalizeSearch(query.Search)
	args := []any{query.LibraryID}
	where := "library_id = ?"
	if query.ParentID == nil {
		if search == "" {
			where += " AND parent_id IS NULL"
		}
	} else {
		where += " AND parent_id = ?"
		args = append(args, *query.ParentID)
	}
	if search != "" {
		where += " AND instr(kino_normalize(title), ?) > 0"
		args = append(args, search)
	}
	if query.Cursor != "" {
		cursor, err := decodeCatalogCursor(query.Cursor)
		if err != nil {
			return CatalogPage{}, err
		}
		where += " AND (sort_title > ? OR (sort_title = ? AND id > ?))"
		args = append(args, cursor.SortTitle, cursor.SortTitle, cursor.ID)
	}
	args = append(args, query.Limit+1)
	rows, err := db.QueryContext(ctx, `SELECT id, library_id, parent_id, kind, title, sort_title, year, overview, season_number, episode_number, artwork_path FROM media_items WHERE `+where+` ORDER BY sort_title, id LIMIT ?`, args...)
	if err != nil {
		return CatalogPage{}, err
	}
	defer rows.Close()
	items := make([]MediaItem, 0, query.Limit+1)
	for rows.Next() {
		item, err := scanMediaItem(rows)
		if err != nil {
			return CatalogPage{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return CatalogPage{}, err
	}
	page := CatalogPage{Items: items}
	if len(items) > query.Limit {
		last := items[query.Limit-1]
		cursor, err := encodeCatalogCursor(last)
		if err != nil {
			return CatalogPage{}, err
		}
		page.Items = items[:query.Limit]
		page.NextCursor = &cursor
	}
	return page, nil
}

func GetMediaItem(ctx context.Context, db *sql.DB, id string) (MediaItem, error) {
	item, err := scanMediaItem(db.QueryRowContext(ctx, `SELECT id, library_id, parent_id, kind, title, sort_title, year, overview, season_number, episode_number, artwork_path FROM media_items WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return MediaItem{}, ErrNotFound
	}
	return item, err
}

func GetArtworkPath(ctx context.Context, db *sql.DB, itemID string) (string, error) {
	var path sql.NullString
	err := db.QueryRowContext(ctx, `SELECT artwork_path FROM media_items WHERE id=?`, itemID).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil || !path.Valid {
		return "", err
	}
	return path.String, nil
}

func ListMediaFiles(ctx context.Context, db *sql.DB, itemID string) ([]MediaFilePath, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, relative_path FROM media_files WHERE media_item_id=? ORDER BY relative_path, id`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := make([]MediaFilePath, 0)
	for rows.Next() {
		var file MediaFilePath
		if err := rows.Scan(&file.ID, &file.RelativePath); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}
func scanMediaItem(row rowScanner, extra ...any) (MediaItem, error) {
	var item MediaItem
	var parent, overview, artwork sql.NullString
	var year, season, episode sql.NullInt64
	fields := []any{&item.ID, &item.LibraryID, &parent, &item.Kind, &item.Title, &item.SortTitle, &year, &overview, &season, &episode, &artwork}
	if err := row.Scan(append(fields, extra...)...); err != nil {
		return MediaItem{}, err
	}
	if parent.Valid {
		value := parent.String
		item.ParentID = &value
	}
	if year.Valid {
		value := int(year.Int64)
		item.Year = &value
	}
	if overview.Valid {
		value := overview.String
		item.Overview = &value
	}
	if season.Valid {
		value := int(season.Int64)
		item.SeasonNumber = &value
	}
	if episode.Valid {
		value := int(episode.Int64)
		item.EpisodeNumber = &value
	}
	item.HasArtwork = artwork.Valid && artwork.String != ""
	if cached := media.CachedOverview(item.Kind, item.ID, item.Title, item.Year); cached != "" {
		item.Overview = &cached
	}
	if !item.HasArtwork {
		_, _, item.HasArtwork = media.CachedPoster(item.Kind, item.ID)
	}
	return item, nil
}
