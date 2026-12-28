package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"kino/internal/domain"
	"strings"
	"time"
)

var ErrNotFound = errors.New("not found")

type User struct {
	ID           string
	Name         string
	PasswordHash string
	Role         string
	Enabled      bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func CountUsers(ctx context.Context, db *sql.DB) (int, error) {
	var count int
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count)
	return count, err
}

func CreateUser(ctx context.Context, db *sql.DB, name, passwordHash, role string) (User, error) {
	name = strings.TrimSpace(name)
	if name == "" || passwordHash == "" || (role != "administrator" && role != "viewer") {
		return User{}, errors.New("invalid user")
	}
	id, err := domain.NewID()
	if err != nil {
		return User{}, err
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	_, err = db.ExecContext(ctx, "INSERT INTO users(id, name, password_hash, role, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)", id, name, passwordHash, role, stamp, stamp)
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return User{ID: id, Name: name, PasswordHash: passwordHash, Role: role, Enabled: true, CreatedAt: now, UpdatedAt: now}, nil
}

func CreateFirstAdministrator(ctx context.Context, db *sql.DB, name, passwordHash string) (User, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return User{}, err
	}
	if count != 0 {
		return User{}, errors.New("unique constraint: setup already complete")
	}
	name = strings.TrimSpace(name)
	if name == "" || passwordHash == "" {
		return User{}, errors.New("invalid user")
	}
	id, err := domain.NewID()
	if err != nil {
		return User{}, err
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, "INSERT INTO users(id,name,password_hash,role,enabled,created_at,updated_at) VALUES(?,?,?,'administrator',1,?,?)", id, name, passwordHash, stamp, stamp); err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return User{ID: id, Name: name, PasswordHash: passwordHash, Role: "administrator", Enabled: true, CreatedAt: now, UpdatedAt: now}, nil
}

func GetUserByName(ctx context.Context, db *sql.DB, name string) (User, error) {
	return scanUser(db.QueryRowContext(ctx, "SELECT id, name, password_hash, role, enabled, created_at, updated_at FROM users WHERE name = ?", strings.TrimSpace(name)))
}

func GetUserByID(ctx context.Context, db *sql.DB, id string) (User, error) {
	return scanUser(db.QueryRowContext(ctx, "SELECT id, name, password_hash, role, enabled, created_at, updated_at FROM users WHERE id = ?", id))
}

func scanUser(row *sql.Row) (User, error) {
	var u User
	var enabled int
	var created, updated string
	if err := row.Scan(&u.ID, &u.Name, &u.PasswordHash, &u.Role, &enabled, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	u.Enabled = enabled == 1
	var err error
	u.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return User{}, err
	}
	u.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return u, err
}

var (
	ErrProtectedAdministrator = errors.New("administrator account cannot be disabled")
	ErrInvalidGrant           = errors.New("invalid library grant")
)

func IsUniqueViolation(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint")
}

func ListUsers(ctx context.Context, db *sql.DB) ([]User, error) {
	rows, err := db.QueryContext(ctx, "SELECT id,name,password_hash,role,enabled,created_at,updated_at FROM users ORDER BY lower(name),id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := make([]User, 0)
	for rows.Next() {
		var user User
		var enabled int
		var created, updated string
		if err := rows.Scan(&user.ID, &user.Name, &user.PasswordHash, &user.Role, &enabled, &created, &updated); err != nil {
			return nil, err
		}
		user.Enabled = enabled == 1
		user.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		user.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func CreateUserWithGrants(ctx context.Context, db *sql.DB, name, passwordHash, role string, libraryIDs []string) (User, error) {
	name = strings.TrimSpace(name)
	if name == "" || passwordHash == "" || (role != "administrator" && role != "viewer") {
		return User{}, errors.New("invalid user")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	id, err := domain.NewID()
	if err != nil {
		return User{}, err
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, "INSERT INTO users(id,name,password_hash,role,enabled,created_at,updated_at) VALUES(?,?,?,?,1,?,?)", id, name, passwordHash, role, stamp, stamp); err != nil {
		return User{}, err
	}
	if err := replaceGrants(ctx, tx, id, libraryIDs); err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return User{ID: id, Name: name, PasswordHash: passwordHash, Role: role, Enabled: true, CreatedAt: now, UpdatedAt: now}, nil
}

func UpdateUser(ctx context.Context, db *sql.DB, userID string, enabled *bool, setGrants bool, libraryIDs []string) (User, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	var user User
	var enabledValue int
	var created, updated string
	err = tx.QueryRowContext(ctx, "SELECT id,name,password_hash,role,enabled,created_at,updated_at FROM users WHERE id=?", userID).Scan(&user.ID, &user.Name, &user.PasswordHash, &user.Role, &enabledValue, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	if enabled != nil && !*enabled && user.Role == "administrator" {
		return User{}, ErrProtectedAdministrator
	}
	now := time.Now().UTC()
	if enabled != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE users SET enabled=?,updated_at=? WHERE id=?", *enabled, now.Format(time.RFC3339Nano), userID); err != nil {
			return User{}, err
		}
	}
	if setGrants {
		if err := replaceGrants(ctx, tx, userID, libraryIDs); err != nil {
			return User{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	updatedUser, err := GetUserByID(ctx, db, userID)
	return updatedUser, err
}
