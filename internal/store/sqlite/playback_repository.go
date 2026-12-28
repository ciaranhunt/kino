package sqlite

import (
	"context"
	"database/sql"
	"errors"
)

type PlaybackFile struct {
	RelativePath string
	ContentType  string
}

// V1 deterministically selects the first indexed file for a playable item.
func GetPlaybackFile(ctx context.Context, db *sql.DB, itemID string) (PlaybackFile, error) {
	var file PlaybackFile
	err := db.QueryRowContext(ctx, "SELECT relative_path,content_type FROM media_files WHERE media_item_id=? ORDER BY relative_path,id LIMIT 1", itemID).Scan(&file.RelativePath, &file.ContentType)
	if errors.Is(err, sql.ErrNoRows) {
		return PlaybackFile{}, ErrNotFound
	}
	return file, err
}
