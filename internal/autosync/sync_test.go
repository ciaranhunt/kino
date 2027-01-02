package autosync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentRequests(t *testing.T) {
	dir := t.TempDir()
	var accepted atomic.Int32
	var callers sync.WaitGroup
	for range 32 {
		callers.Go(func() {
			ok, err := Request(dir)
			if err != nil {
				t.Error(err)
			}
			if ok {
				accepted.Add(1)
			}
		})
	}
	callers.Wait()
	if accepted.Load() != 1 {
		t.Fatal(accepted.Load())
	}
	if status, err := Read(dir); err != nil || status.State != "queued" {
		t.Fatal(status, err)
	}
}

func TestWatchPublicationAndRecovery(t *testing.T) {
	dir := t.TempDir()
	fallback := filepath.Join(dir, "legacy")
	if err := os.Mkdir(fallback, 0700); err != nil {
		t.Fatal(err)
	}
	if Current(dir, fallback) != fallback {
		t.Fatal("lost fallback")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan string, 1)
	finish := make(chan error)
	done := make(chan error, 1)
	go func() {
		done <- Watch(ctx, dir, time.Hour, func(stage, previous string) error {
			if err := os.Mkdir(stage, 0700); err != nil {
				return err
			}
			started <- previous
			select {
			case err := <-finish:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	wait := func(state string) Status {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			status, err := Read(dir)
			if err != nil {
				t.Fatal(err)
			}
			if status.State == state {
				return status
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timeout waiting for", state)
		return Status{}
	}
	wait("running")
	if previous := <-started; previous != "" {
		t.Fatal(previous)
	}
	if err := Watch(ctx, dir, time.Hour, nil); err == nil {
		t.Fatal("second worker accepted")
	}
	if ok, err := Request(dir); ok || err != nil {
		t.Fatal(ok, err)
	}
	finish <- nil
	first := wait("success")
	active := Current(dir, fallback)
	if active == fallback || first.FinishedAt.IsZero() || first.StartedAt.IsZero() {
		t.Fatal(first)
	}
	if ok, err := Request(dir); !ok || err != nil {
		t.Fatal(ok, err)
	}
	wait("running")
	if previous := <-started; previous != active {
		t.Fatal(previous)
	}
	if status := wait("running"); status.Version != first.Version || status.FinishedAt != first.FinishedAt || status.Message != first.Message {
		t.Fatal(status)
	}
	finish <- errors.New("secret-token")
	failed := wait("failed")
	if strings.Contains(failed.Message, "secret-token") || Current(dir, fallback) != active {
		t.Fatal(failed)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	_, err := update(dir, func(status *Status) bool { status.State = "running"; return true })
	if err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, ".kino-stage-"+first.Version)
	if err := os.Mkdir(stale, 0700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		ctx, stop := context.WithCancel(t.Context())
		err := Watch(ctx, dir, time.Hour, func(stage, previous string) error {
			stop()
			return os.Mkdir(stage, 0700)
		})
		stop()
		if err != nil {
			t.Fatal(err)
		}
		wait("success")
	}
	for _, path := range []string{active, stale} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal(path, err)
		}
	}
	versions, err := filepath.Glob(filepath.Join(dir, "v-*"))
	if err != nil || len(versions) != 2 {
		t.Fatal(versions, err)
	}
	if _, err := os.Stat(fallback); err != nil {
		t.Fatal(err)
	}
}

func TestBackgroundRequestDuringBuild(t *testing.T) {
	dir := t.TempDir()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	runs := 0
	err := Watch(ctx, dir, time.Hour, func(stage, previous string) error {
		runs++
		if runs == 1 {
			for range 3 {
				if err := RequestBackground(dir); err != nil {
					return err
				}
			}
			status, err := Read(dir)
			if err != nil || status.State != "running" || !status.Rerun {
				t.Fatal(status, err)
			}
			if ok, err := Request(dir); ok || err != nil {
				t.Fatal(ok, err)
			}
			return errors.New("first build failed")
		}
		stop()
		return os.Mkdir(stage, 0700)
	})
	if err != nil || runs != 2 {
		t.Fatal(runs, err)
	}
	if status, err := Read(dir); err != nil || status.State != "success" || status.Rerun {
		t.Fatal(status, err)
	}
}

func TestScheduledAndUnsafePaths(t *testing.T) {
	dir := t.TempDir()
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	runs := 0
	err := Watch(ctx, dir, time.Millisecond, func(stage, previous string) error {
		runs++
		if runs == 2 {
			stop()
		}
		return os.Mkdir(stage, 0700)
	})
	if err != nil || runs != 2 {
		t.Fatal(runs, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(`{"state":"success","version":"../outside"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if Current(dir, "legacy") != "legacy" {
		t.Fatal("unsafe pointer accepted")
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if ok, err := Request(dir); ok || err == nil {
		t.Fatal("unsafe directory accepted")
	}
}

func TestFailedSyncRetriesWithoutManualRequest(t *testing.T) {
	dir := t.TempDir()
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	runs := 0
	err := Watch(ctx, dir, 10*time.Millisecond, func(stage, previous string) error {
		runs++
		if runs == 1 {
			return errors.New("transient failure")
		}
		stop()
		return os.Mkdir(stage, 0700)
	})
	if err != nil || runs != 2 || Current(dir, "") == "" {
		t.Fatal(runs, err)
	}
}
