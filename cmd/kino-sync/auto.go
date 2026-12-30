package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type syncStatus struct {
	State      string `json:"state"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
	Message    string `json:"message"`
}

type worker struct {
	dir, cache string
	interval   time.Duration
	sync       func(options) error
	config     options
}

func runAuto(config options, duration string) error {
	if config.stage != "" || config.previous != "" || config.apply != "" {
		return errors.New("-auto manages staging, previous artwork and publication")
	}
	if config.database == "" {
		config.database = os.Getenv("KINO_DATABASE")
	}
	if duration == "" {
		duration = "24h"
	}
	interval, err := time.ParseDuration(duration)
	if err != nil || interval <= 0 {
		return errors.New("invalid automatic sync interval")
	}
	w := worker{
		dir: os.Getenv("KINO_SYNC_DIR"), cache: os.Getenv("KINO_POSTER_CACHE"),
		interval: interval, sync: syncFromEnvironment, config: config,
	}
	if w.dir == "" || w.cache == "" || config.database == "" {
		return errors.New("-auto requires KINO_SYNC_DIR, KINO_POSTER_CACHE and a database")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := w.run(ctx); err != nil {
		return errors.New("自动同步无法启动或写入状态，请检查目录、权限和其他同步进程")
	}
	return nil
}

// Lock both directories so different control paths cannot share a cache writer.
func lockDirectory(path string) (*os.File, error) {
	stat, err := os.Lstat(path)
	if err != nil || !stat.IsDir() || stat.Mode().Perm()&0022 != 0 {
		return nil, errors.New("unsafe sync directory")
	}
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

func (w worker) run(ctx context.Context) error {
	if err := os.MkdirAll(w.dir, 0700); err != nil {
		return err
	}
	for _, path := range []string{w.dir, w.cache} {
		lock, err := lockDirectory(path)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	if err := cleanTemporaryFiles(w.dir, ".kino-status-"); err != nil {
		return err
	}
	if err := w.writeStatus(syncStatus{State: "idle", Message: "等待同步"}); err != nil {
		return err
	}
	// A pending request or interrupted run is covered by the startup sync.
	var next time.Time
	for ctx.Err() == nil {
		requested, err := w.requested()
		if err != nil {
			return err
		}
		if requested || !time.Now().Before(next) {
			if err := w.runOnce(); err != nil {
				return err
			}
			next = time.Now().Add(w.interval)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(min(time.Second, time.Until(next))):
		}
	}
	return nil
}

func (w worker) requested() (bool, error) {
	stat, err := os.Lstat(filepath.Join(w.dir, "request"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return stat.Mode().IsRegular() && stat.Size() == 0, nil
}

func (w worker) writeStatus(status syncStatus) error {
	data, err := json.Marshal(status)
	if err != nil {
		return err
	}
	return replaceFile(w.dir, "status.json", ".kino-status-", data)
}

func (w worker) runOnce() error {
	status := syncStatus{State: "running", StartedAt: time.Now().UTC().Format(time.RFC3339), Message: "正在同步 MoviePilot"}
	if err := w.writeStatus(status); err != nil {
		return err
	}
	if err := w.publishVersion(); err != nil {
		status.State, status.Message = "failed", "同步失败，请检查配置、媒体库和图片来源"
	} else {
		status.State, status.Message = "success", "同步完成，已更新海报缓存"
	}
	status.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	if err := w.writeStatus(status); err != nil {
		return err
	}
	// Coalesce requests received during a scheduled run as well as those that started it.
	requested, err := w.requested()
	if err != nil || !requested {
		return err
	}
	return os.Remove(filepath.Join(w.dir, "request"))
}

func replaceFile(dir, name, prefix string, data []byte) error {
	file, err := os.CreateTemp(dir, prefix)
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, name))
}

func cleanTemporaryFiles(dir, prefix string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) && entry.Type().IsRegular() {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
