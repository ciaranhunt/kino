package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

var errStoreClosed = errors.New("SQLite store is not open")

type migration struct {
	version int
	name    string
	sql     string
}

func Migrate(ctx context.Context, db *sql.DB, source fs.FS) error {
	if db == nil {
		return errStoreClosed
	}
	entries, err := fs.ReadDir(source, ".")
	if err != nil {
		return fmt.Errorf("read migration directory: %w", err)
	}
	items := make([]migration, 0, len(entries))
	seenVersions := make(map[int]string)
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" {
			continue
		}
		base := strings.TrimSuffix(entry.Name(), ".sql")
		versionText, name, ok := strings.Cut(base, "_")
		if !ok || name == "" {
			return fmt.Errorf("invalid migration filename %q: expected NNNN_name.sql", entry.Name())
		}
		version, err := strconv.Atoi(versionText)
		if err != nil || version < 1 {
			return fmt.Errorf("invalid migration version in %q", entry.Name())
		}
		if previous, exists := seenVersions[version]; exists {
			return fmt.Errorf("duplicate migration version %d in %q and %q", version, previous, entry.Name())
		}
		seenVersions[version] = entry.Name()
		contents, err := fs.ReadFile(source, entry.Name())
		if err != nil {
			return fmt.Errorf("read migration %q: %w", entry.Name(), err)
		}
		items = append(items, migration{version: version, name: entry.Name(), sql: string(contents)})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].version < items[j].version })
	const createLedger = "CREATE TABLE IF NOT EXISTS schema_migrations (" +
		"version INTEGER PRIMARY KEY NOT NULL," +
		"name TEXT NOT NULL," +
		"applied_at TEXT NOT NULL)"
	if _, err := db.ExecContext(ctx, createLedger); err != nil {
		return fmt.Errorf("create schema migration ledger: %w", err)
	}
	rows, err := db.QueryContext(ctx, "SELECT version, name FROM schema_migrations")
	if err != nil {
		return fmt.Errorf("read schema migration ledger: %w", err)
	}
	for rows.Next() {
		var version int
		var name string
		if err := rows.Scan(&version, &name); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read schema migration record: %w", err)
		}
		if availableName, ok := seenVersions[version]; !ok || availableName != name {
			_ = rows.Close()
			return fmt.Errorf("database has unknown migration %d named %q", version, name)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate schema migration ledger: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close schema migration ledger: %w", err)
	}

	for _, item := range items {
		var existingName string
		err := db.QueryRowContext(ctx, "SELECT name FROM schema_migrations WHERE version = ?", item.version).Scan(&existingName)
		if err == nil {
			if existingName != item.name {
				return fmt.Errorf("migration %d was applied as %q, found %q", item.version, existingName, item.name)
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("check migration %d: %w", item.version, err)
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %q: %w", item.name, err)
		}
		if _, err = tx.ExecContext(ctx, item.sql); err == nil {
			_, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)", item.version, item.name, time.Now().UTC().Format(time.RFC3339Nano))
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %q: %w", item.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %q: %w", item.name, err)
		}
	}
	return nil
}
