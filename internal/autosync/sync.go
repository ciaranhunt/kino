// Package autosync coordinates a single cache writer and independent readers.
package autosync

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type Status struct {
	State      string    `json:"state"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Message    string    `json:"message"`
	Version    string    `json:"version"`
	Rerun      bool      `json:"rerun,omitempty"`
}

// Read returns idle before the first request. Version always denotes the last
// successful publication, including while a new sync is running or has failed.
func Read(dir string) (Status, error) {
	if dir == "" {
		return Status{State: "idle"}, nil
	}
	path := filepath.Join(dir, "status.json")
	stat, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Status{State: "idle"}, nil
	}
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 8192 {
		return Status{}, errors.New("unsafe sync status")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Status{}, err
	}
	var status Status
	if err := json.Unmarshal(data, &status); err != nil {
		return Status{}, err
	}
	if status.Version != "" && !versionName.MatchString(status.Version) {
		return Status{}, errors.New("invalid sync version")
	}
	switch status.State {
	case "idle", "queued", "running", "failed", "success":
		return status, nil
	default:
		return Status{}, errors.New("invalid sync state")
	}
}

func Current(dir, fallback string) string {
	status, err := Read(dir)
	if err != nil || status.Version == "" {
		return fallback
	}
	path := filepath.Join(dir, status.Version)
	if stat, err := os.Lstat(path); err == nil && stat.IsDir() {
		return path
	}
	return fallback
}

func lock(dir, name string, flags int) (*os.File, error) {
	if dir == "" {
		return nil, errors.New("missing sync directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	stat, err := os.Lstat(dir)
	if err != nil || !stat.IsDir() || stat.Mode().Perm()&0022 != 0 {
		return nil, errors.New("unsafe sync directory")
	}
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|flags); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// A single rename commits both the status and the current version pointer.
func update(dir string, change func(*Status) bool) (bool, error) {
	guard, err := lock(dir, ".status.lock", 0)
	if err != nil {
		return false, err
	}
	defer guard.Close()
	status, err := Read(dir)
	if err != nil || !change(&status) {
		return false, err
	}
	file, err := os.CreateTemp(dir, ".status-")
	if err != nil {
		return false, err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(status)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	err = os.Rename(file.Name(), filepath.Join(dir, "status.json"))
	return err == nil, err
}

// Request persists a single pending run, even if the worker has yet to start.
func Request(dir string) (bool, error) {
	return update(dir, func(status *Status) bool {
		if status.State == "queued" || status.State == "running" {
			return false
		}
		status.State = "queued"
		return true
	})
}

// RequestBackground coalesces notifications into one pending run, including
// notifications that arrive while the current build is already reading data.
func RequestBackground(dir string) error {
	_, err := update(dir, func(status *Status) bool {
		switch status.State {
		case "queued":
			return false
		case "running":
			if status.Rerun {
				return false
			}
			status.Rerun = true
		default:
			status.State = "queued"
		}
		return true
	})
	return err
}

// Watch runs immediately on startup, then at interval after completion or on
// demand. build must create and validate stage. Keep the current version and
// its predecessor so readers can finish using the previous path.
func Watch(ctx context.Context, dir string, interval time.Duration, build func(stage, previous string) error) error {
	if interval <= 0 {
		return errors.New("sync interval must be positive")
	}
	worker, err := lock(dir, ".worker.lock", syscall.LOCK_NB)
	if err != nil {
		return err
	}
	defer worker.Close()
	if err := prune(dir, "", ""); err != nil {
		return err
	}
	var next time.Time
	for ctx.Err() == nil {
		var previous string
		started, err := update(dir, func(status *Status) bool {
			if time.Now().Before(next) && status.State != "queued" {
				return false
			}
			if status.Version != "" {
				previous = filepath.Join(dir, status.Version)
			}
			status.State = "running"
			status.Rerun = false
			status.StartedAt = time.Now().UTC()
			return true
		})
		if err != nil {
			return err
		}
		if started {
			version, err := publish(dir, previous, build)
			_, writeErr := update(dir, func(status *Status) bool {
				status.FinishedAt = time.Now().UTC()
				if err != nil {
					status.State = "failed"
					// Build errors may contain URLs, paths or credentials.
					status.Message = "同步失败，请检查配置、媒体库和图片来源"
				} else {
					status.State = "success"
					status.Version = version
					status.Message = "同步完成"
				}
				if status.Rerun {
					status.State = "queued"
					status.Rerun = false
				}
				return true
			})
			if writeErr != nil {
				return writeErr
			}
			if err == nil {
				if err := prune(dir, version, previous); err != nil {
					return err
				}
			}
			next = time.Now().Add(interval)
			if err != nil {
				next = time.Now().Add(min(interval, 5*time.Minute))
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(min(time.Until(next), time.Second)):
		}
	}
	return nil
}
