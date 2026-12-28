package sqlite

import (
	"context"
	"database/sql"
	"time"
)

func HasLibraryAccess(ctx context.Context, db *sql.DB, userID, role, libraryID string) (bool, error) {
	var exists int
	var err error
	if role == "administrator" {
		err = db.QueryRowContext(ctx, "SELECT 1 FROM libraries WHERE id=? AND enabled=1", libraryID).Scan(&exists)
	} else {
		err = db.QueryRowContext(ctx, `SELECT 1 FROM libraries l JOIN user_library_grants g ON g.library_id=l.id WHERE l.id=? AND l.enabled=1 AND g.user_id=?`, libraryID, userID).Scan(&exists)
	}
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func ListLibrariesForUser(ctx context.Context, db *sql.DB, userID, role string) ([]Library, error) {
	query := `SELECT id, name, type, root_path, enabled, created_at, updated_at FROM libraries WHERE enabled=1`
	args := []any{}
	if role != "administrator" {
		query += ` AND id IN (SELECT library_id FROM user_library_grants WHERE user_id=?)`
		args = append(args, userID)
	}
	query += ` ORDER BY name, id`
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Library, 0)
	for rows.Next() {
		var item Library
		var enabled int
		var created, updated string
		if err := rows.Scan(&item.ID, &item.Name, &item.Type, &item.RootPath, &enabled, &created, &updated); err != nil {
			return nil, err
		}
		item.Enabled = enabled == 1
		item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		item.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func LibraryExists(ctx context.Context, db *sql.DB, libraryID string) (bool, error) {
	var count int
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM libraries WHERE id=? AND enabled=1", libraryID).Scan(&count)
	return count == 1, err
}

func ListLibraryGrants(ctx context.Context, db *sql.DB, userID string) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT library_id FROM user_library_grants WHERE user_id=? ORDER BY library_id", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]string, 0)
	for rows.Next() {
		var libraryID string
		if err := rows.Scan(&libraryID); err != nil {
			return nil, err
		}
		result = append(result, libraryID)
	}
	return result, rows.Err()
}

func replaceGrants(ctx context.Context, tx *sql.Tx, userID string, libraryIDs []string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM user_library_grants WHERE user_id=?", userID); err != nil {
		return err
	}
	for _, libraryID := range libraryIDs {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM libraries WHERE id=? AND enabled=1", libraryID).Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			return ErrInvalidGrant
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO user_library_grants(user_id,library_id) VALUES(?,?)", userID, libraryID); err != nil {
			return err
		}
	}
	return nil
}
