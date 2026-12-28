package app

import (
	"context"
	"database/sql"
	"kino/internal/media"
	"kino/internal/store/sqlite"
)

type PlaybackService struct{ DB *sql.DB }

func (s PlaybackService) Item(ctx context.Context, user sqlite.User, id string) (sqlite.MediaItem, error) {
	_, item, err := (Authorizer{DB: s.DB}).RequirePlayableItem(ctx, user, id)
	if err != nil {
		return sqlite.MediaItem{}, err
	}
	return item, nil
}

func (s PlaybackService) Stream(ctx context.Context, user sqlite.User, id string) (*media.Stream, error) {
	item, err := s.Item(ctx, user, id)
	if err != nil {
		return nil, err
	}
	library, err := sqlite.GetLibrary(ctx, s.DB, item.LibraryID)
	if err != nil {
		return nil, err
	}
	file, err := sqlite.GetPlaybackFile(ctx, s.DB, id)
	if err != nil {
		return nil, err
	}
	stream, err := media.OpenStream(library.RootPath, file.RelativePath, file.ContentType)
	if err != nil {
		return nil, sqlite.ErrNotFound
	}
	return stream, nil
}
