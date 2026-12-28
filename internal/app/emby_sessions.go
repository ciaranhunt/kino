package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"kino/internal/store/sqlite"
)

type EmbySessions struct{ DB *sql.DB }

func (s EmbySessions) ServerID(ctx context.Context) (string, error) {
	var id string
	err := s.DB.QueryRowContext(ctx, "SELECT id FROM emby_server").Scan(&id)
	return id, err
}

func (s EmbySessions) Login(ctx context.Context, username, password string) (sqlite.User, string, error) {
	user, err := (AuthService{DB: s.DB}).Authenticate(ctx, username, password)
	if err != nil {
		return sqlite.User{}, "", err
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return sqlite.User{}, "", err
	}
	token := hex.EncodeToString(random[:])
	hash := sha256.Sum256([]byte(token))
	now := time.Now()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return sqlite.User{}, "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM emby_sessions WHERE expires_at<=?", now.Unix()); err != nil {
		return sqlite.User{}, "", err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO emby_sessions (token_hash,user_id,expires_at) VALUES (?,?,?)",
		hash[:], user.ID, now.Add(30*24*time.Hour).Unix()); err != nil {
		return sqlite.User{}, "", err
	}
	return user, token, tx.Commit()
}

func (s EmbySessions) User(ctx context.Context, token string) (sqlite.User, error) {
	if len(token) != 64 {
		return sqlite.User{}, ErrUnauthorized
	}
	hash := sha256.Sum256([]byte(token))
	var id string
	err := s.DB.QueryRowContext(ctx, "SELECT user_id FROM emby_sessions WHERE token_hash=? AND expires_at>?",
		hash[:], time.Now().Unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return sqlite.User{}, ErrUnauthorized
	}
	if err != nil {
		return sqlite.User{}, err
	}
	return (AuthService{DB: s.DB}).CurrentUser(ctx, id)
}

func (s EmbySessions) Logout(ctx context.Context, token string) error {
	hash := sha256.Sum256([]byte(token))
	_, err := s.DB.ExecContext(ctx, "DELETE FROM emby_sessions WHERE token_hash=?", hash[:])
	return err
}
