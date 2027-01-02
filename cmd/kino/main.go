package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"kino/internal/app"
	"kino/internal/auth"
	"kino/internal/config"
	"kino/internal/httpapi/emby"
	"kino/internal/httpapi/v1"
	"kino/internal/moviepilot"
	"kino/internal/store/sqlite"
	"kino/internal/transcode"
	"kino/internal/web"
	"kino/migrations"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	store, err := sqlite.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer store.Close()

	if err := sqlite.Migrate(context.Background(), store.DB, migrations.FS); err != nil {
		return err
	}
	recoveredScans, err := sqlite.RecoverInterruptedScans(context.Background(), store.DB)
	if err != nil {
		return err
	}
	if recoveredScans > 0 {
		slog.Warn("recovered interrupted scans", "count", recoveredScans)
	}

	sessions, err := auth.NewSessionManager(cfg.SessionSecret, cfg.SecureCookies)
	if err != nil {
		return err
	}
	transcodeConfig, err := transcode.LoadConfig()
	if err != nil {
		return err
	}
	transcoder := transcode.NewManager(transcodeConfig)
	defer transcoder.Close()
	slog.Info("playback transcoding configured",
		"enabled", transcoder.Enabled(),
		"mode", transcodeConfig.Mode,
		"hardware", transcodeConfig.Hardware,
	)
	slog.Info("metadata sync configured", "enabled", config.SyncDir() != "")
	api := v1.NewRouterWithTranscoder(store.DB, sessions, transcoder)
	root := http.NewServeMux()
	if err := emby.RegisterWithTranscoder(context.Background(), root, store.DB, transcoder); err != nil {
		return err
	}
	root.Handle("/api/", api)
	root.Handle("/", web.NewHandler(store.DB, sessions))

	server := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           v1.RequestID(emby.RequestLog(root)),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var background sync.WaitGroup
	background.Go(func() {
		(app.ScanService{DB: store.DB}).WatchRefresh(ctx)
	})
	background.Go(func() { moviepilot.Watch(ctx, config.SyncDir(), cfg.DatabasePath) })
	defer func() {
		stop()
		background.Wait()
	}()
	serverErr := make(chan error, 1)
	go func() {
		slog.Info("server listening", "address", cfg.ListenAddr, "database", cfg.DatabasePath)
		serverErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return err
	}
	err = <-serverErr
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
