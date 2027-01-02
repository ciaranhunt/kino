package moviepilot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"syscall"
	"time"

	"kino/internal/autosync"
)

func Watch(ctx context.Context, dir, database string) {
	if dir == "" {
		return
	}
	interval := 24 * time.Hour
	if value := os.Getenv("KINO_SYNC_INTERVAL"); value != "" {
		var err error
		interval, err = time.ParseDuration(value)
		if err != nil || interval <= 0 {
			slog.Error("invalid KINO_SYNC_INTERVAL")
			return
		}
	}
	views := os.Getenv("KINO_VIEWS_DIR")
	if views == "" {
		views = "/media"
	}
	config := options{database: database, views: views, overrides: os.Getenv("KINO_SYNC_OVERRIDES"), previous: os.Getenv("KINO_POSTER_CACHE")}
	for ctx.Err() == nil {
		err := autosync.Watch(ctx, dir, interval, func(stage, previous string) error {
			run := config
			run.stage = stage
			if previous != "" {
				run.previous = previous
			}
			token, err := readToken(os.Getenv("MOVIEPILOT_TOKEN_FILE"))
			if err != nil {
				return err
			}
			api, err := newClient(ctx, os.Getenv("MOVIEPILOT_URL"), token)
			if err != nil {
				return err
			}
			defer api.http.CloseIdleConnections()
			return api.run(run)
		})
		if err == nil || ctx.Err() != nil {
			return
		}
		slog.Warn("metadata worker unavailable, retrying", "retry_in", time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

func readToken(path string) (string, error) {
	invalid := errors.New("invalid private MoviePilot token file")
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", invalid
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 || stat.Size() > 8192 {
		return "", invalid
	}
	data, err := io.ReadAll(io.LimitReader(file, 8193))
	token := strings.TrimSpace(string(data))
	if err != nil || len(data) > 8192 || token == "" || strings.ContainsAny(token, "\r\n\x00") {
		return "", invalid
	}
	return token, nil
}
