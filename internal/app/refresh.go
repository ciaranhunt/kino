package app

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"kino/internal/autosync"
	"kino/internal/config"
	"kino/internal/store/sqlite"
)

// Start the window on the first notification so a long batch cannot postpone the scan indefinitely.
const refreshDelay = 10 * time.Second

// QueueRefresh schedules maintenance for the currently authorized libraries.
func QueueRefresh(ctx context.Context, db *sql.DB, libraryIDs []string) error {
	return QueueRefreshForKey(ctx, db, "", libraryIDs)
}

// Keep the first deadline and track each grant separately. Revoking the last
// contributing grant removes the pending request, even if another key exists.
func QueueRefreshForKey(ctx context.Context, db *sql.DB, keyID string, libraryIDs []string) error {
	if len(libraryIDs) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	due := time.Now().Add(refreshDelay).UnixMilli()
	const grants = ` FROM refresh_key_libraries g JOIN libraries l ON l.id=g.library_id
		WHERE l.enabled=1 AND g.library_id=? AND (?='' OR g.key_id=?)`
	for _, id := range libraryIDs {
		result, err := tx.ExecContext(ctx, `INSERT INTO refresh_queue(library_id, due_at)
			SELECT DISTINCT g.library_id, ?`+grants+`
			ON CONFLICT(library_id) DO UPDATE SET generation = refresh_queue.generation + 1,
				due_at = CASE WHEN generation = claimed_generation THEN excluded.due_at ELSE due_at END`, due, id, keyID, keyID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if keyID != "" && count == 0 {
			return ErrUnauthorized
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO refresh_queue_grants(library_id, key_id, generation)
			SELECT g.library_id, g.key_id, (SELECT generation FROM refresh_queue WHERE library_id=g.library_id)`+grants+`
			ON CONFLICT(library_id,key_id) DO UPDATE SET generation=excluded.generation`, id, keyID, keyID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func queueAuthorizedLibraries(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT g.library_id FROM refresh_key_libraries g
		WHERE NOT EXISTS (SELECT 1 FROM scans s WHERE s.library_id=g.library_id
		AND s.status='completed' AND julianday(s.finished_at)>julianday('now','-1 day'))`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return QueueRefresh(ctx, db, ids)
}

// WatchRefresh recovers pending work on startup and reconciles authorized
// libraries daily. The caller cancels and joins the worker before closing DB.
func (s ScanService) WatchRefresh(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var nextMaintenance time.Time
	for ctx.Err() == nil {
		if !time.Now().Before(nextMaintenance) {
			if err := queueAuthorizedLibraries(ctx, s.DB); err != nil {
				slog.Error("queue authorized libraries", "error", err)
			} else {
				nextMaintenance = time.Now().Add(time.Minute)
			}
		}
		if err := s.runDueRefreshes(ctx); err != nil && ctx.Err() == nil {
			slog.Error("process refresh queue", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s ScanService) runDueRefreshes(ctx context.Context) error {
	s.deliverRefreshSync(ctx)
	for ctx.Err() == nil {
		scan, library, err := sqlite.ClaimRefreshScan(ctx, s.DB, time.Now().UnixMilli())
		if errors.Is(err, sqlite.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.run(ctx, scan.ID, library, true); err != nil {
			slog.Warn("library refresh failed", "library", library.ID, "error", err)
			continue
		}
		s.deliverRefreshSync(ctx)
	}
	return ctx.Err()
}

// Acknowledge only the request we delivered. A newer publication must survive
// a concurrent write to the worker's status file.
func (s ScanService) deliverRefreshSync(ctx context.Context) {
	var generation int64
	err := s.DB.QueryRowContext(ctx, `SELECT generation FROM refresh_sync WHERE id=1`).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if dir := config.SyncDir(); err == nil && dir != "" {
		err = autosync.RequestBackground(dir)
	}
	if err == nil {
		_, err = s.DB.ExecContext(ctx, `DELETE FROM refresh_sync WHERE id=1 AND generation=?`, generation)
	}
	if err != nil && ctx.Err() == nil {
		slog.Error("request background sync", "error", err)
	}
}
