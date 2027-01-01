package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"kino/internal/domain"
	"strings"
	"time"
)

var (
	ErrScanActive     = errors.New("a scan is already active for this library")
	ErrScanTransition = errors.New("invalid scan state transition")
)

const interruptedScanSummary = "scan interrupted by service restart"

type Scan struct {
	ID, LibraryID, Status                               string
	StartedAt, FinishedAt                               *time.Time
	FilesSeen, ItemsCreated, ItemsUpdated, ItemsRemoved int
	ErrorSummary                                        string
}

func StartScan(ctx context.Context, db *sql.DB, libraryID string) (Scan, error) {
	id, err := insertScan(ctx, db, libraryID)
	if err != nil {
		return Scan{}, err
	}
	return GetScan(ctx, db, id)
}

func insertScan(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, libraryID string) (string, error) {
	id, err := domain.NewID()
	if err != nil {
		return "", err
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO scans(id,library_id,status) VALUES (?, ?, 'queued')", id, libraryID); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique constraint") {
			return "", ErrScanActive
		}
		return "", err
	}
	return id, nil
}

// Keep the grants and claimed generation until the scan reaches a terminal
// state. The completion trigger acknowledges only the generation we scanned.
func ClaimRefreshScan(ctx context.Context, db *sql.DB, now int64) (Scan, Library, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Scan{}, Library{}, err
	}
	defer tx.Rollback()
	var library Library
	err = tx.QueryRowContext(ctx, `SELECT l.id,l.root_path,l.type FROM refresh_queue q
		JOIN libraries l ON l.id=q.library_id AND l.enabled=1
		WHERE q.due_at<=? AND q.scan_id IS NULL AND EXISTS (SELECT 1 FROM refresh_queue_grants g WHERE g.library_id=l.id)
		AND NOT EXISTS (SELECT 1 FROM scans s WHERE s.library_id=l.id AND s.status IN ('queued','running'))
		ORDER BY q.due_at,l.id LIMIT 1`, now).Scan(&library.ID, &library.RootPath, &library.Type)
	if errors.Is(err, sql.ErrNoRows) {
		return Scan{}, Library{}, ErrNotFound
	}
	if err != nil {
		return Scan{}, Library{}, err
	}
	id, err := insertScan(ctx, tx, library.ID)
	if err != nil {
		return Scan{}, Library{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE refresh_queue SET scan_id=?, claimed_generation=generation WHERE library_id=?`, id, library.ID); err != nil {
		return Scan{}, Library{}, err
	}
	if err := tx.Commit(); err != nil {
		return Scan{}, Library{}, err
	}
	library.Enabled = true
	return Scan{ID: id, LibraryID: library.ID, Status: "queued"}, library, nil
}
func GetScan(ctx context.Context, db *sql.DB, id string) (Scan, error) {
	var s Scan
	var started, finished sql.NullString
	err := db.QueryRowContext(ctx, "SELECT id,library_id,status,started_at,finished_at,files_seen,items_created,items_updated,items_removed,COALESCE(error_summary,'') FROM scans WHERE id = ?", id).Scan(&s.ID, &s.LibraryID, &s.Status, &started, &finished, &s.FilesSeen, &s.ItemsCreated, &s.ItemsUpdated, &s.ItemsRemoved, &s.ErrorSummary)
	if errors.Is(err, sql.ErrNoRows) {
		return Scan{}, ErrNotFound
	}
	if err != nil {
		return Scan{}, err
	}
	if started.Valid {
		v, _ := time.Parse(time.RFC3339Nano, started.String)
		s.StartedAt = &v
	}
	if finished.Valid {
		v, _ := time.Parse(time.RFC3339Nano, finished.String)
		s.FinishedAt = &v
	}
	return s, nil
}
func MarkScanRunning(ctx context.Context, db *sql.DB, id string) error {
	result, err := db.ExecContext(ctx, "UPDATE scans SET status='running', started_at=? WHERE id=? AND status='queued'", time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrScanTransition
	}
	return nil
}
func MarkScanCompleted(ctx context.Context, db *sql.DB, id string, files, created, updated, removed int) error {
	result, err := db.ExecContext(ctx, "UPDATE scans SET status='completed',finished_at=?,files_seen=?,items_created=?,items_updated=?,items_removed=? WHERE id=? AND status='running'", time.Now().UTC().Format(time.RFC3339Nano), files, created, updated, removed, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrScanTransition
	}
	return nil
}
func MarkScanFailed(ctx context.Context, db *sql.DB, id string, summary string) error {
	result, err := db.ExecContext(ctx, "UPDATE scans SET status='failed',finished_at=?,error_summary=? WHERE id=? AND status IN ('queued','running')", time.Now().UTC().Format(time.RFC3339Nano), summary, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrScanTransition
	}
	return nil
}

// RecoverInterruptedScans fails scans left queued or running by a previous
// process. Transactions published with ReplaceCatalogAndCompleteScan cannot be
// left half-complete, so startup recovery never needs to modify the catalog.
func RecoverInterruptedScans(ctx context.Context, db *sql.DB) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// Interrupted work can resume immediately. Keep any newer notification's deadline.
	if _, err := tx.ExecContext(ctx, `UPDATE refresh_queue SET scan_id=NULL, claimed_generation=NULL
		WHERE scan_id IN (SELECT id FROM scans WHERE status IN ('queued','running'))`); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE scans
		SET status='failed',finished_at=?,error_summary=?
		WHERE status IN ('queued','running')`,
		time.Now().UTC().Format(time.RFC3339Nano), interruptedScanSummary)
	if err != nil {
		return 0, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(affected), tx.Commit()
}

func ListScans(ctx context.Context, db *sql.DB, libraryID string, limit int) ([]Scan, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("scan limit must be between 1 and 100")
	}
	rows, err := db.QueryContext(ctx, "SELECT id FROM scans WHERE library_id=? ORDER BY COALESCE(started_at, '') DESC, id DESC LIMIT ?", libraryID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	result := make([]Scan, 0, len(ids))
	for _, id := range ids {
		scan, err := GetScan(ctx, db, id)
		if err != nil {
			return nil, err
		}
		result = append(result, scan)
	}
	return result, nil
}
