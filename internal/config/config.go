package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const minimumSessionSecretBytes = 32

type Config struct {
	ListenAddr    string
	DatabasePath  string
	SessionSecret []byte
	SecureCookies bool
}

func SyncDir() string {
	return strings.TrimSpace(os.Getenv("KINO_SYNC_DIR"))
}

func Load() (Config, error) {
	listenAddr := envOr("KINO_LISTEN_ADDR", "127.0.0.1:8090")
	databasePath := envOr("KINO_DATABASE", "./data/kino.sqlite")
	secureCookies, err := parseBoolEnv("KINO_SECURE_COOKIES", false)
	if err != nil {
		return Config{}, err
	}
	secret := []byte(os.Getenv("KINO_SESSION_SECRET"))
	return New(listenAddr, databasePath, secret, secureCookies)
}

func New(listenAddr, databasePath string, sessionSecret []byte, secureCookies bool) (Config, error) {
	listenAddr = strings.TrimSpace(listenAddr)
	if listenAddr == "" {
		return Config{}, errors.New("listen address must not be empty")
	}
	if strings.TrimSpace(databasePath) == "" {
		return Config{}, errors.New("database path must not be empty")
	}
	if len(sessionSecret) < minimumSessionSecretBytes {
		return Config{}, fmt.Errorf("session secret must contain at least %d bytes", minimumSessionSecretBytes)
	}

	databasePath = filepath.Clean(databasePath)
	if databasePath != ":memory:" && !filepath.IsAbs(databasePath) {
		absPath, err := filepath.Abs(databasePath)
		if err != nil {
			return Config{}, fmt.Errorf("resolve database path: %w", err)
		}
		databasePath = absPath
	}

	return Config{
		ListenAddr:    listenAddr,
		DatabasePath:  databasePath,
		SessionSecret: append([]byte(nil), sessionSecret...),
		SecureCookies: secureCookies,
	}, nil
}

func NormalizeMediaRoot(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("media root must not be empty")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve media root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(absPath))
	if err != nil {
		return "", fmt.Errorf("resolve media root symlinks: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("inspect media root: %w", err)
	}
	if !info.IsDir() {
		return "", errors.New("media root must be a directory")
	}
	return filepath.Clean(resolved), nil
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func parseBoolEnv(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean: %w", key, err)
	}
	return parsed, nil
}
