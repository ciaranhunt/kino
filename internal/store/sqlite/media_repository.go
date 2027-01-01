package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"kino/internal/domain"
	"kino/internal/scanner"
)

type CatalogStats struct {
	FilesSeen    int
	ItemsCreated int
	ItemsUpdated int
	ItemsRemoved int
}

func ReplaceCatalog(ctx context.Context, db *sql.DB, libraryID, scanID string, items []scanner.Discovered) (CatalogStats, error) {
	return replaceCatalog(ctx, db, libraryID, scanID, items, false, false)
}

// ReplaceCatalogAndCompleteScan atomically publishes the new catalog and the
// scan's completed status. If the server stops before commit, neither change
// becomes visible and startup recovery can fail the scan without touching the
// previous catalog.
func ReplaceCatalogAndCompleteScan(ctx context.Context, db *sql.DB, libraryID, scanID string, items []scanner.Discovered) (CatalogStats, error) {
	return replaceCatalog(ctx, db, libraryID, scanID, items, true, false)
}

func PublishRefreshScan(ctx context.Context, db *sql.DB, libraryID, scanID string, items []scanner.Discovered) (CatalogStats, error) {
	return replaceCatalog(ctx, db, libraryID, scanID, items, true, true)
}

func replaceCatalog(ctx context.Context, db *sql.DB, libraryID, scanID string, items []scanner.Discovered, completeScan, automatic bool) (CatalogStats, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return CatalogStats{}, err
	}
	defer tx.Rollback()
	stats := CatalogStats{FilesSeen: len(items)}
	if automatic {
		var authorized, populated bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM refresh_queue q
			JOIN libraries l ON l.id=q.library_id AND l.enabled=1 WHERE q.scan_id=? AND q.library_id=?),
			EXISTS(SELECT 1 FROM media_items WHERE library_id=?)`, scanID, libraryID, libraryID).Scan(&authorized, &populated)
		if err != nil {
			return stats, err
		}
		if !authorized {
			return stats, ErrScanTransition
		}
		if len(items) == 0 && populated {
			return stats, fmt.Errorf("automatic scan found no media in a populated library")
		}
	}

	existingItems := make(map[string]string)
	existingFiles := make(map[string]string)
	rows, err := tx.QueryContext(ctx, "SELECT media_item_id, id, relative_path FROM media_files WHERE media_item_id IN (SELECT id FROM media_items WHERE library_id = ?)", libraryID)
	if err != nil {
		return stats, err
	}
	for rows.Next() {
		var itemID, fileID, path string
		if err := rows.Scan(&itemID, &fileID, &path); err != nil {
			rows.Close()
			return stats, err
		}
		existingItems[path], existingFiles[path] = itemID, fileID
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return stats, err
	}
	if err := rows.Close(); err != nil {
		return stats, err
	}

	seen := make(map[string]bool, len(items))
	parentIDs := make(map[string]string)
	ensureParent := func(kind, title string, parent *string, number *int, year int, meta scanner.ParentMetadata, artworkPath string) (string, error) {
		source := "filename"
		if meta != (scanner.ParentMetadata{}) {
			source = "mixed"
		}
		if meta.Title != "" {
			title = meta.Title
		}
		if meta.Year > 0 {
			year = meta.Year
		}
		key := kind + "|"
		if parent != nil {
			key += *parent + "|"
		}
		if number != nil {
			key += fmt.Sprintf("%d|", *number)
		}
		key += title
		if id, ok := parentIDs[key]; ok {
			return id, nil
		}
		var parentValue any
		if parent != nil {
			parentValue = *parent
		}
		var numberValue any
		if number != nil {
			numberValue = *number
		}
		var id string
		err := tx.QueryRowContext(ctx, "SELECT id FROM media_items WHERE library_id=? AND parent_id IS ? AND kind=? AND title=? AND season_number IS ? LIMIT 1", libraryID, parentValue, kind, title, numberValue).Scan(&id)
		if err != nil && err != sql.ErrNoRows {
			return "", err
		}
		if err == sql.ErrNoRows {
			id, err = domain.NewID()
			if err != nil {
				return "", err
			}
		}
		stamp := time.Now().UTC().Format(time.RFC3339Nano)
		_, err = tx.ExecContext(ctx, "INSERT INTO media_items(id,library_id,parent_id,kind,title,sort_title,year,overview,artwork_path,season_number,metadata_source,created_at,updated_at,last_seen_scan_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET metadata_source=excluded.metadata_source,year=excluded.year,overview=excluded.overview,artwork_path=excluded.artwork_path,updated_at=excluded.updated_at,last_seen_scan_id=excluded.last_seen_scan_id", id, libraryID, parent, kind, title, title, nullableYear(year), nullableText(meta.Overview), nullableText(artworkPath), numberValue, source, stamp, stamp, scanID)
		if err != nil {
			return "", err
		}
		parentIDs[key] = id
		return id, nil
	}

	for _, item := range items {
		var parent *string
		if item.Kind == "episode" {
			seriesID, err := ensureParent("series", item.SeriesTitle, nil, nil, item.Year, item.Series, item.SeriesArtworkPath)
			if err != nil {
				return stats, err
			}
			seasonNumber := item.SeasonNumber
			seasonID, err := ensureParent("season", fmt.Sprintf("Season %02d", seasonNumber), &seriesID, &seasonNumber, item.Year, item.Season, item.SeasonArtworkPath)
			if err != nil {
				return stats, err
			}
			parent = &seasonID
		}

		id, exists := existingItems[item.RelativePath]
		if exists {
			stats.ItemsUpdated++
		} else {
			id, err = domain.NewID()
			if err != nil {
				return stats, err
			}
			stats.ItemsCreated++
		}
		seen[item.RelativePath] = true
		stamp := time.Now().UTC().Format(time.RFC3339Nano)
		_, err := tx.ExecContext(ctx, "INSERT INTO media_items(id,library_id,parent_id,kind,title,sort_title,year,overview,artwork_path,season_number,episode_number,metadata_source,created_at,updated_at,last_seen_scan_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET parent_id=excluded.parent_id,title=excluded.title,sort_title=excluded.sort_title,year=excluded.year,overview=excluded.overview,artwork_path=excluded.artwork_path,season_number=excluded.season_number,episode_number=excluded.episode_number,metadata_source=excluded.metadata_source,updated_at=excluded.updated_at,last_seen_scan_id=excluded.last_seen_scan_id", id, libraryID, parent, item.Kind, item.Title, item.Title, nullableYear(item.Year), nullableText(item.Overview), nullableText(item.ArtworkPath), nullableInt(item.SeasonNumber), nullableInt(item.EpisodeNumber), "mixed", stamp, stamp, scanID)
		if err != nil {
			return stats, err
		}

		fileID := existingFiles[item.RelativePath]
		if fileID == "" {
			fileID, err = domain.NewID()
			if err != nil {
				return stats, err
			}
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO media_files(id,media_item_id,relative_path,size_bytes,modified_at,content_type,etag) VALUES(?,?,?,?,?,?,?) ON CONFLICT(media_item_id,relative_path) DO UPDATE SET size_bytes=excluded.size_bytes,modified_at=excluded.modified_at,content_type=excluded.content_type,etag=excluded.etag", fileID, id, item.RelativePath, item.SizeBytes, item.ModifiedAt.UTC().Format(time.RFC3339Nano), item.ContentType, item.ETag)
		if err != nil {
			return stats, err
		}
	}

	rows, err = tx.QueryContext(ctx, "SELECT id, relative_path FROM media_files WHERE media_item_id IN (SELECT id FROM media_items WHERE library_id = ?)", libraryID)
	if err != nil {
		return stats, err
	}
	var staleIDs []string
	for rows.Next() {
		var fileID, path string
		if err := rows.Scan(&fileID, &path); err != nil {
			rows.Close()
			return stats, err
		}
		if !seen[path] {
			staleIDs = append(staleIDs, fileID)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return stats, err
	}
	if err := rows.Close(); err != nil {
		return stats, err
	}
	for _, id := range staleIDs {
		if _, err := tx.ExecContext(ctx, "DELETE FROM media_files WHERE id = ?", id); err != nil {
			return stats, err
		}
		stats.ItemsRemoved++
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM media_items WHERE library_id = ? AND kind IN ('movie','episode') AND last_seen_scan_id != ?", libraryID, scanID); err != nil {
		return stats, err
	}
	// Remove empty seasons first so a renamed show disappears in this scan.
	for _, kind := range []string{"season", "series"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM media_items WHERE library_id = ? AND kind = ? AND id NOT IN (SELECT parent_id FROM media_items WHERE parent_id IS NOT NULL)", libraryID, kind); err != nil {
			return stats, err
		}
	}
	if completeScan {
		result, err := tx.ExecContext(ctx, `UPDATE scans
			SET status='completed',finished_at=?,files_seen=?,items_created=?,items_updated=?,items_removed=?
			WHERE id=? AND library_id=? AND status='running'`,
			time.Now().UTC().Format(time.RFC3339Nano),
			stats.FilesSeen, stats.ItemsCreated, stats.ItemsUpdated, stats.ItemsRemoved,
			scanID, libraryID)
		if err != nil {
			return stats, err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return stats, err
		}
		if affected != 1 {
			return stats, ErrScanTransition
		}
	}
	if err := tx.Commit(); err != nil {
		return stats, err
	}
	return stats, nil
}

func nullableYear(value int) any {
	if value == 0 {
		return nil
	}
	return value
}
func nullableInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}
func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}
