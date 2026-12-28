package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type PlaybackProgress struct {
	PositionMs int64      `json:"positionMs"`
	DurationMs int64      `json:"durationMs"`
	Completed  bool       `json:"completed"`
	UpdatedAt  *time.Time `json:"updatedAt"`
}

func GetProgress(ctx context.Context, db *sql.DB, userID, itemID string) (PlaybackProgress, error) {
	var progress PlaybackProgress
	var state, stamp string
	err := db.QueryRowContext(ctx, "SELECT position_ms,duration_ms,state,updated_at FROM playback_progress WHERE user_id=? AND media_item_id=?", userID, itemID).Scan(&progress.PositionMs, &progress.DurationMs, &state, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return progress, nil
	}
	if err != nil {
		return PlaybackProgress{}, err
	}
	updated, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return PlaybackProgress{}, err
	}
	progress.UpdatedAt = &updated
	progress.Completed = state == "completed"
	return progress, nil
}

func SaveProgress(ctx context.Context, db *sql.DB, userID, itemID string, progress PlaybackProgress) (PlaybackProgress, error) {
	now := time.Now().UTC()
	state := "in_progress"
	if progress.Completed {
		state = "completed"
	}
	_, err := db.ExecContext(ctx, "INSERT INTO playback_progress(user_id,media_item_id,position_ms,duration_ms,state,updated_at) VALUES(?,?,?,?,?,?) ON CONFLICT(user_id,media_item_id) DO UPDATE SET position_ms=excluded.position_ms,duration_ms=excluded.duration_ms,state=excluded.state,updated_at=excluded.updated_at", userID, itemID, progress.PositionMs, progress.DurationMs, state, now.Format(time.RFC3339Nano))
	if err != nil {
		return PlaybackProgress{}, err
	}
	progress.UpdatedAt = &now
	return progress, nil
}
