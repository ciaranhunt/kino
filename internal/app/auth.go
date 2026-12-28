package app

import (
	"context"
	"database/sql"
	"errors"

	"kino/internal/auth"
	"kino/internal/store/sqlite"
)

type AuthService struct{ DB *sql.DB }

func (s AuthService) Authenticate(ctx context.Context, username, credential string) (sqlite.User, error) {
	user, err := sqlite.GetUserByName(ctx, s.DB, username)
	if errors.Is(err, sqlite.ErrNotFound) || (err == nil && !user.Enabled) {
		return sqlite.User{}, ErrUnauthorized
	}
	if err != nil {
		return sqlite.User{}, err
	}
	valid, err := auth.VerifyPassword(user.PasswordHash, credential)
	if err != nil || !valid {
		return sqlite.User{}, ErrUnauthorized
	}
	return user, nil
}

func (s AuthService) CurrentUser(ctx context.Context, userID string) (sqlite.User, error) {
	return (Authorizer{DB: s.DB}).CurrentUser(ctx, userID)
}
