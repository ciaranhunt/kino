package sqlite

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"path"
	"strings"
	"time"

	"kino/internal/domain"
)

const RefreshTokenPrefix = "kino_refresh_"

var ErrInvalidRefreshKey = errors.New("invalid refresh key")

type RefreshKey struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	CreatedAt time.Time        `json:"createdAt"`
	Libraries []RefreshLibrary `json:"libraries"`
}

type RefreshLibrary struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Name string `json:"name"`
	Type string `json:"type"`
}

func CreateRefreshKey(ctx context.Context, db *sql.DB, name string, libraries []RefreshLibrary) (RefreshKey, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 256 || len(libraries) == 0 {
		return RefreshKey{}, "", ErrInvalidRefreshKey
	}
	id, err := domain.NewID()
	if err != nil {
		return RefreshKey{}, "", err
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return RefreshKey{}, "", err
	}
	token := RefreshTokenPrefix + hex.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(token))
	key := RefreshKey{ID: id, Name: name, CreatedAt: time.Now().UTC()}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return RefreshKey{}, "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO refresh_keys(id,name,token_hash,created_at) VALUES(?,?,?,?)`, id, name, hash[:], key.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		return RefreshKey{}, "", err
	}
	for _, library := range libraries {
		library.Path = strings.TrimSpace(library.Path)
		if !path.IsAbs(library.Path) || strings.ContainsRune(library.Path, 0) || len(library.Path) > 4096 {
			return RefreshKey{}, "", ErrInvalidRefreshKey
		}
		library.Path = path.Clean(library.Path)
		err := tx.QueryRowContext(ctx, `SELECT name,type FROM libraries WHERE id=? AND enabled=1`, library.ID).Scan(&library.Name, &library.Type)
		if errors.Is(err, sql.ErrNoRows) {
			return RefreshKey{}, "", ErrInvalidRefreshKey
		}
		if err != nil {
			return RefreshKey{}, "", err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO refresh_key_libraries(key_id,library_id,path) VALUES(?,?,?) ON CONFLICT DO NOTHING`, id, library.ID, library.Path)
		if err != nil {
			return RefreshKey{}, "", err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return RefreshKey{}, "", err
		}
		if count != 1 {
			return RefreshKey{}, "", ErrInvalidRefreshKey
		}
		key.Libraries = append(key.Libraries, library)
	}
	if err := tx.Commit(); err != nil {
		return RefreshKey{}, "", err
	}
	return key, token, nil
}

func ListRefreshKeys(ctx context.Context, db *sql.DB) ([]RefreshKey, error) {
	return queryRefreshKeys(ctx, db, "")
}

func LookupRefreshKey(ctx context.Context, db *sql.DB, token string) (RefreshKey, error) {
	if !strings.HasPrefix(token, RefreshTokenPrefix) || len(token) != len(RefreshTokenPrefix)+64 {
		return RefreshKey{}, ErrNotFound
	}
	hash := sha256.Sum256([]byte(token))
	keys, err := queryRefreshKeys(ctx, db, "WHERE k.token_hash=?", hash[:])
	if err != nil {
		return RefreshKey{}, err
	}
	if len(keys) == 0 || len(keys[0].Libraries) == 0 {
		return RefreshKey{}, ErrNotFound
	}
	return keys[0], nil
}

func queryRefreshKeys(ctx context.Context, db *sql.DB, filter string, args ...any) ([]RefreshKey, error) {
	rows, err := db.QueryContext(ctx, `SELECT k.id,k.name,k.created_at,l.id,l.name,l.type,g.path
 FROM refresh_keys k LEFT JOIN refresh_key_libraries g ON g.key_id=k.id
 LEFT JOIN libraries l ON l.id=g.library_id AND l.enabled=1 `+filter+` ORDER BY k.created_at DESC,k.id,l.name,l.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []RefreshKey{}
	for rows.Next() {
		var key RefreshKey
		var stamp string
		var id, name, kind, mapping sql.NullString
		if err := rows.Scan(&key.ID, &key.Name, &stamp, &id, &name, &kind, &mapping); err != nil {
			return nil, err
		}
		if len(keys) == 0 || keys[len(keys)-1].ID != key.ID {
			key.CreatedAt, err = time.Parse(time.RFC3339Nano, stamp)
			if err != nil {
				return nil, err
			}
			key.Libraries = []RefreshLibrary{}
			keys = append(keys, key)
		}
		if id.Valid {
			current := &keys[len(keys)-1]
			current.Libraries = append(current.Libraries, RefreshLibrary{ID: id.String, Name: name.String, Type: kind.String, Path: mapping.String})
		}
	}
	return keys, rows.Err()
}

func (key RefreshKey) AllowsLibrary(id string) bool {
	for _, library := range key.Libraries {
		if library.ID == id {
			return true
		}
	}
	return false
}

// Resolve library and item IDs against the same live grants, including episode and season IDs.
func RefreshTargetLibrary(ctx context.Context, db *sql.DB, keyID, target string) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, `SELECT l.id FROM refresh_key_libraries g
 JOIN libraries l ON l.id=g.library_id AND l.enabled=1
 WHERE g.key_id=? AND (l.id=? OR l.id=(SELECT library_id FROM media_items WHERE id=?))`, keyID, target, target).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

func SearchRefreshItems(ctx context.Context, db *sql.DB, keyID, parent, term string, movies, series bool, start, limit int) ([]CatalogEntry, int, error) {
	const scope = ` FROM media_items m
 JOIN refresh_key_libraries g ON g.library_id=m.library_id
 JOIN libraries l ON l.id=m.library_id AND l.enabled=1
 WHERE g.key_id=? AND (?='' OR m.library_id=?)
 AND ((? AND m.kind='movie') OR (? AND m.kind='series'))
 AND (?='' OR instr(lower(m.title),lower(?))>0)`
	args := []any{keyID, parent, parent, movies, series, term, term}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*)`+scope, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit == 0 || start >= total {
		return nil, total, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.id,m.library_id,m.kind,m.title,m.year`+scope+`
 ORDER BY (m.title=? COLLATE NOCASE) DESC,m.sort_title,m.id LIMIT ? OFFSET ?`, append(args, term, limit, start)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var items []CatalogEntry
	for rows.Next() {
		var item CatalogEntry
		if err := rows.Scan(&item.ID, &item.LibraryID, &item.Kind, &item.Title, &item.Year); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func DeleteRefreshKey(ctx context.Context, db *sql.DB, id string) error {
	result, err := db.ExecContext(ctx, `DELETE FROM refresh_keys WHERE id=?`, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}
