package sqlite

import (
	"context"
	"database/sql"
)

// AdminCatalogEntry is the small catalog view used by the setup and library
// management page. File paths are relative to the configured library root.
type AdminCatalogEntry struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Title         string   `json:"title"`
	ParentID      *string  `json:"parentId"`
	RelativePaths []string `json:"relativePaths"`
}

func ListAdminCatalog(ctx context.Context, db *sql.DB, libraryID string) ([]AdminCatalogEntry, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.id, m.kind, m.title, m.parent_id, f.relative_path
		FROM media_items AS m LEFT JOIN media_files AS f ON f.media_item_id = m.id
		WHERE m.library_id = ? ORDER BY m.kind, m.sort_title, m.id, f.relative_path`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]AdminCatalogEntry, 0)
	positions := make(map[string]int)
	for rows.Next() {
		var id, kind, title string
		var parent, path sql.NullString
		if err := rows.Scan(&id, &kind, &title, &parent, &path); err != nil {
			return nil, err
		}
		index, exists := positions[id]
		if !exists {
			entry := AdminCatalogEntry{ID: id, Kind: kind, Title: title, RelativePaths: []string{}}
			if parent.Valid {
				value := parent.String
				entry.ParentID = &value
			}
			entries = append(entries, entry)
			index = len(entries) - 1
			positions[id] = index
		}
		if path.Valid {
			entries[index].RelativePaths = append(entries[index].RelativePaths, path.String)
		}
	}
	return entries, rows.Err()
}
