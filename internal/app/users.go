package app

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"kino/internal/auth"
	"kino/internal/store/sqlite"
)

var (
	ErrInvalidUser      = errors.New("username, password or library grants are invalid")
	ErrUserExists       = errors.New("username already exists")
	ErrProtectedAccount = errors.New("the administrator account cannot be disabled")
)

type UserService struct{ DB *sql.DB }

type UserUpdate struct {
	Enabled    *bool
	LibraryIDs []string
	SetGrants  bool
}

func (s UserService) List(ctx context.Context) ([]sqlite.User, error) {
	return sqlite.ListUsers(ctx, s.DB)
}

func (s UserService) Grants(ctx context.Context, userID string) ([]string, error) {
	return sqlite.ListLibraryGrants(ctx, s.DB, userID)
}

func (s UserService) Create(ctx context.Context, username, credential string, libraryIDs []string) (sqlite.User, []string, error) {
	username = strings.TrimSpace(username)
	if username == "" || !auth.ValidNewPassword(credential) {
		return sqlite.User{}, nil, ErrInvalidUser
	}
	grants, err := uniqueLibraryIDs(ctx, s.DB, libraryIDs)
	if err != nil {
		return sqlite.User{}, nil, err
	}
	passwordHash, err := auth.HashPassword(credential)
	if err != nil {
		return sqlite.User{}, nil, ErrInvalidUser
	}
	user, err := sqlite.CreateUserWithGrants(ctx, s.DB, username, passwordHash, "viewer", grants)
	if err != nil {
		if errors.Is(err, sqlite.ErrInvalidGrant) {
			return sqlite.User{}, nil, ErrInvalidUser
		}
		if sqlite.IsUniqueViolation(err) {
			return sqlite.User{}, nil, ErrUserExists
		}
		return sqlite.User{}, nil, err
	}
	return user, grants, nil
}

func (s UserService) Update(ctx context.Context, userID string, update UserUpdate) (sqlite.User, []string, error) {
	if update.Enabled == nil && !update.SetGrants {
		return sqlite.User{}, nil, ErrInvalidUser
	}
	if update.SetGrants {
		grants, err := uniqueLibraryIDs(ctx, s.DB, update.LibraryIDs)
		if err != nil {
			return sqlite.User{}, nil, err
		}
		update.LibraryIDs = grants
	}
	user, err := sqlite.UpdateUser(ctx, s.DB, userID, update.Enabled, update.SetGrants, update.LibraryIDs)
	if errors.Is(err, sqlite.ErrProtectedAdministrator) {
		return sqlite.User{}, nil, ErrProtectedAccount
	}
	if errors.Is(err, sqlite.ErrInvalidGrant) {
		return sqlite.User{}, nil, ErrInvalidUser
	}
	if err != nil {
		return sqlite.User{}, nil, err
	}
	grants, err := sqlite.ListLibraryGrants(ctx, s.DB, userID)
	if err != nil {
		return sqlite.User{}, nil, err
	}
	return user, grants, nil
}

func uniqueLibraryIDs(ctx context.Context, db *sql.DB, libraryIDs []string) ([]string, error) {
	seen := make(map[string]struct{}, len(libraryIDs))
	unique := make([]string, 0, len(libraryIDs))
	for _, raw := range libraryIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, ErrInvalidUser
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		exists, err := sqlite.LibraryExists(ctx, db, id)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrInvalidUser
		}
		unique = append(unique, id)
	}
	return unique, nil
}
