package sqlite

import (
	"context"
	"database/sql"
	"strings"
)

type CatalogSelection struct {
	ID         string
	ParentID   string
	LibraryID  string
	Recursive  bool
	Kinds      []string
	Search     string
	Sort       string
	Descending bool
	Resume     bool
	Limit      int
	Offset     int
}

type CatalogEntry struct {
	MediaItem
	SeriesID   string
	SeriesName string
	SeasonID   string
	PositionMs int64
	DurationMs int64
	Completed  bool
}

func SelectCatalog(ctx context.Context, db *sql.DB, user User, query CatalogSelection) ([]CatalogEntry, int, error) {
	const from = ` FROM media_items m
	JOIN libraries l ON l.id=m.library_id AND l.enabled=1
	LEFT JOIN media_items p ON p.id=m.parent_id
	LEFT JOIN media_items g ON g.id=p.parent_id
	LEFT JOIN playback_progress progress ON progress.media_item_id=m.id AND progress.user_id=?`
	where := []string{"(?='administrator' OR EXISTS(SELECT 1 FROM user_library_grants a WHERE a.user_id=? AND a.library_id=m.library_id))"}
	args := []any{user.ID, user.Role, user.ID}
	if query.ID != "" {
		where = append(where, "m.id=?")
		args = append(args, query.ID)
	}
	if query.LibraryID != "" {
		where = append(where, "m.library_id=?")
		args = append(args, query.LibraryID)
	}
	switch {
	case query.ParentID != "" && query.Recursive:
		where = append(where, "(m.parent_id=? OR p.parent_id=?)")
		args = append(args, query.ParentID, query.ParentID)
	case query.ParentID != "":
		where = append(where, "m.parent_id=?")
		args = append(args, query.ParentID)
	case !query.Recursive:
		where = append(where, "m.parent_id IS NULL")
	}
	if len(query.Kinds) != 0 {
		where = append(where, "m.kind IN (?"+strings.Repeat(",?", len(query.Kinds)-1)+")")
		for _, kind := range query.Kinds {
			args = append(args, kind)
		}
	}
	if search := NormalizeSearch(query.Search); search != "" {
		where = append(where, "instr(kino_normalize(m.title), ?) > 0")
		args = append(args, search)
	}
	if query.Resume {
		where = append(where, "progress.position_ms>0 AND progress.state='in_progress'")
	}
	order := "m.sort_title"
	switch query.Sort {
	case "recent":
		order = "m.created_at"
	case "played":
		order = "progress.updated_at"
	case "episode":
		order = "COALESCE(m.season_number,0), COALESCE(m.episode_number,0)"
	}
	if query.Descending {
		order = strings.ReplaceAll(order, ", ", " DESC, ") + " DESC"
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	scope := from + " WHERE " + strings.Join(where, " AND ")
	var total int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*)"+scope, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.id,m.library_id,m.parent_id,m.kind,m.title,m.sort_title,
	m.year,m.overview,m.season_number,m.episode_number,m.artwork_path,
	CASE WHEN m.kind='season' THEN COALESCE(p.id,'') WHEN m.kind='episode' THEN COALESCE(g.id,'') ELSE '' END,
	CASE WHEN m.kind='season' THEN COALESCE(p.title,'') WHEN m.kind='episode' THEN COALESCE(g.title,'') ELSE '' END,
	CASE WHEN m.kind='episode' THEN COALESCE(p.id,'') ELSE '' END,
	COALESCE(progress.position_ms,0),COALESCE(progress.duration_ms,0),COALESCE(progress.state='completed',0)`+
		scope+" ORDER BY "+order+",m.id LIMIT ? OFFSET ?", append(args, query.Limit, query.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]CatalogEntry, 0)
	for rows.Next() {
		var entry CatalogEntry
		item, err := scanMediaItem(rows, &entry.SeriesID, &entry.SeriesName, &entry.SeasonID,
			&entry.PositionMs, &entry.DurationMs, &entry.Completed)
		if err != nil {
			return nil, 0, err
		}
		entry.MediaItem = item
		items = append(items, entry)
	}
	return items, total, rows.Err()
}
