package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"kino/internal/config"
	"kino/internal/domain"
	"strings"
	"time"
)

type Library struct {
	ID, Name, Type, RootPath string
	Enabled                  bool
	CreatedAt, UpdatedAt     time.Time
}

func CreateLibrary(ctx context.Context, db *sql.DB, name, kind, rootPath string) (Library, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Library{}, errors.New("library name must not be empty")
	}
	if kind != "movies" && kind != "series" {
		return Library{}, errors.New("library type must be movies or series")
	}
	rootPath, err := config.NormalizeMediaRoot(rootPath)
	if err != nil {
		return Library{}, err
	}
	id, err := domain.NewID()
	if err != nil {
		return Library{}, err
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	_, err = db.ExecContext(ctx, "INSERT INTO libraries(id, name, type, root_path, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, 1, ?, ?)", id, name, kind, rootPath, stamp, stamp)
	if err != nil {
		return Library{}, fmt.Errorf("create library: %w", err)
	}
	return Library{ID: id, Name: name, Type: kind, RootPath: rootPath, Enabled: true, CreatedAt: now, UpdatedAt: now}, nil
}

func GetLibrary(ctx context.Context, db *sql.DB, id string) (Library, error) {
	var l Library
	var enabled int
	var created, updated string
	err := db.QueryRowContext(ctx, "SELECT id, name, type, root_path, enabled, created_at, updated_at FROM libraries WHERE id = ?", id).Scan(&l.ID, &l.Name, &l.Type, &l.RootPath, &enabled, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Library{}, ErrNotFound
	}
	if err != nil {
		return Library{}, err
	}
	l.Enabled = enabled == 1
	l.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return Library{}, err
	}
	l.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return l, err
}

func ListLibraries(ctx context.Context, db *sql.DB) ([]Library, error) {
	rows, err := db.QueryContext(ctx, "SELECT id, name, type, root_path, enabled, created_at, updated_at FROM libraries WHERE enabled = 1 ORDER BY name, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Library
	for rows.Next() {
		var l Library
		var enabled int
		var created, updated string
		if err := rows.Scan(&l.ID, &l.Name, &l.Type, &l.RootPath, &enabled, &created, &updated); err != nil {
			return nil, err
		}
		l.Enabled = enabled == 1
		l.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		l.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
		if err != nil {
			return nil, err
		}
		result = append(result, l)
	}
	return result, rows.Err()
}

func DeleteLibrary(ctx context.Context, db *sql.DB, id string) error {
	result, err := db.ExecContext(ctx, "DELETE FROM libraries WHERE id = ?", id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}
