package app

import (
	"context"
	"database/sql"
	"errors"

	"kino/internal/store/sqlite"
)

var (
	ErrUnauthorized          = errors.New("authentication required")
	ErrAdministratorRequired = errors.New("administrator access required")
)

type Authorizer struct{ DB *sql.DB }

func (a Authorizer) CurrentUser(ctx context.Context, userID string) (sqlite.User, error) {
	user, err := sqlite.GetUserByID(ctx, a.DB, userID)
	if errors.Is(err, sqlite.ErrNotFound) || (err == nil && !user.Enabled) {
		return sqlite.User{}, ErrUnauthorized
	}
	return user, err
}

func (a Authorizer) RequireLibrary(ctx context.Context, user sqlite.User, libraryID string) (sqlite.User, error) {
	current, err := a.CurrentUser(ctx, user.ID)
	if err != nil {
		return sqlite.User{}, err
	}
	allowed, err := sqlite.HasLibraryAccess(ctx, a.DB, current.ID, current.Role, libraryID)
	if err != nil {
		return sqlite.User{}, err
	}
	if !allowed {
		return sqlite.User{}, sqlite.ErrNotFound
	}
	return current, nil
}

func (a Authorizer) RequireItem(ctx context.Context, user sqlite.User, itemID string) (sqlite.User, sqlite.MediaItem, error) {
	current, err := a.CurrentUser(ctx, user.ID)
	if err != nil {
		return sqlite.User{}, sqlite.MediaItem{}, err
	}
	item, err := sqlite.GetMediaItem(ctx, a.DB, itemID)
	if err != nil {
		return sqlite.User{}, sqlite.MediaItem{}, err
	}
	allowed, err := sqlite.HasLibraryAccess(ctx, a.DB, current.ID, current.Role, item.LibraryID)
	if err != nil {
		return sqlite.User{}, sqlite.MediaItem{}, err
	}
	if !allowed {
		return sqlite.User{}, sqlite.MediaItem{}, sqlite.ErrNotFound
	}
	return current, item, nil
}

func (a Authorizer) RequireAdministrator(ctx context.Context, user sqlite.User) (sqlite.User, error) {
	current, err := a.CurrentUser(ctx, user.ID)
	if err != nil {
		return sqlite.User{}, err
	}
	if current.Role != "administrator" {
		return sqlite.User{}, ErrAdministratorRequired
	}
	return current, nil
}

func (a Authorizer) RequireAdministratorID(ctx context.Context, userID string) (sqlite.User, error) {
	current, err := a.CurrentUser(ctx, userID)
	if err != nil {
		return sqlite.User{}, err
	}
	if current.Role != "administrator" {
		return sqlite.User{}, ErrAdministratorRequired
	}
	return current, nil
}

func (a Authorizer) RequirePlayableItem(ctx context.Context, user sqlite.User, itemID string) (sqlite.User, sqlite.MediaItem, error) {
	current, item, err := a.RequireItem(ctx, user, itemID)
	if err != nil {
		return sqlite.User{}, sqlite.MediaItem{}, err
	}
	if item.Kind != "movie" && item.Kind != "episode" {
		return sqlite.User{}, sqlite.MediaItem{}, sqlite.ErrNotFound
	}
	return current, item, nil
}

func (a Authorizer) LibrariesForUser(ctx context.Context, user sqlite.User) ([]sqlite.Library, error) {
	current, err := a.CurrentUser(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	libraries, err := sqlite.ListLibrariesForUser(ctx, a.DB, current.ID, current.Role)
	if err != nil {
		return nil, err
	}
	return libraries, nil
}
