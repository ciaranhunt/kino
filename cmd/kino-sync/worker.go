package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"kino/internal/autosync"
)

func runWatch(config options, dir, duration string) error {
	if config.stage != "" || config.apply != "" || config.database == "" {
		return errors.New("-watch requires -database and manages staging and publication")
	}
	if duration == "" {
		duration = "24h"
	}
	interval, err := time.ParseDuration(duration)
	if err != nil || interval <= 0 {
		return errors.New("invalid automatic sync interval")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return autosync.Watch(ctx, dir, interval, func(stage, previous string) error {
		run := config
		run.stage = stage
		run.images = &artwork{}
		if previous != "" {
			run.previous = previous
		}
		return syncFromEnvironment(run)
	})
}

func syncFromEnvironment(config options) error {
	token := os.Getenv("MOVIEPILOT_TOKEN")
	if path := os.Getenv("MOVIEPILOT_TOKEN_FILE"); path != "" {
		stat, err := os.Lstat(path)
		if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 || stat.Size() > 8192 {
			return errors.New("invalid private token file")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(data))
	}
	api, err := newClient(os.Getenv("MOVIEPILOT_URL"), token)
	if err != nil {
		return err
	}
	return api.run(config)
}
