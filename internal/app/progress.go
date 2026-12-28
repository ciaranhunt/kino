package app

import (
	"context"
	"database/sql"
	"errors"

	"kino/internal/store/sqlite"
)

var ErrInvalidProgress = errors.New("progress must be nonnegative and position must not exceed a known duration")

type ProgressUpdate struct {
	PositionMs int64
	DurationMs int64
	Completed  bool
}

type ProgressService struct{ DB *sql.DB }

func (s ProgressService) Get(ctx context.Context, user sqlite.User, itemID string) (sqlite.PlaybackProgress, error) {
	if _, err := (PlaybackService{DB: s.DB}).Item(ctx, user, itemID); err != nil {
		return sqlite.PlaybackProgress{}, err
	}
	return sqlite.GetProgress(ctx, s.DB, user.ID, itemID)
}

func (s ProgressService) Save(ctx context.Context, user sqlite.User, itemID string, update ProgressUpdate) (sqlite.PlaybackProgress, error) {
	if _, err := (PlaybackService{DB: s.DB}).Item(ctx, user, itemID); err != nil {
		return sqlite.PlaybackProgress{}, err
	}
	if update.PositionMs < 0 || update.DurationMs < 0 || (update.DurationMs > 0 && update.PositionMs > update.DurationMs) {
		return sqlite.PlaybackProgress{}, ErrInvalidProgress
	}
	progress := sqlite.PlaybackProgress{
		PositionMs: update.PositionMs,
		DurationMs: update.DurationMs,
		Completed:  update.Completed || (update.DurationMs > 0 && update.PositionMs == update.DurationMs),
	}
	return sqlite.SaveProgress(ctx, s.DB, user.ID, itemID, progress)
}
