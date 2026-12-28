package app

import (
	"context"
	"database/sql"
	"errors"
	"kino/internal/auth"
	"kino/internal/store/sqlite"
	"strings"
)

var ErrSetupComplete = errors.New("initial setup is already complete")

type SetupService struct{ DB *sql.DB }

func (s SetupService) Required(ctx context.Context) (bool, error) {
	count, err := sqlite.CountUsers(ctx, s.DB)
	return count == 0, err
}
func (s SetupService) CreateAdministrator(ctx context.Context, username, Password string) (sqlite.User, error) {
	required, err := s.Required(ctx)
	if err != nil {
		return sqlite.User{}, err
	}
	if !required {
		return sqlite.User{}, ErrSetupComplete
	}
	hash, err := auth.HashPassword(Password)
	if err != nil {
		return sqlite.User{}, err
	}
	user, err := sqlite.CreateFirstAdministrator(ctx, s.DB, username, hash)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint") {
		return sqlite.User{}, ErrSetupComplete
	}
	return user, err
}
