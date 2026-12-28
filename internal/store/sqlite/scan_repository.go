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
	id, err := domain.NewID()
	if err != nil {
		return Scan{}, err
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO scans(id,library_id,status) VALUES (?, ?, 'queued')", id, libraryID); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique constraint") {
			return Scan{}, ErrScanActive
		}
		return Scan{}, err
	}
	return GetScan(ctx, db, id)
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
	result, err := db.ExecContext(ctx, `UPDATE scans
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
	return int(affected), nil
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
