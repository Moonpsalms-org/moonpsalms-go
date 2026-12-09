package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sayafx/moonpsalms-go/internal/config"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/store"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 2 || (os.Args[1] != "serve" && os.Args[1] != "migrate") {
		return errors.New("usage: server <serve|migrate>")
	}
	var cfg config.Server
	var err error
	if os.Args[1] == "serve" {
		cfg, err = config.LoadServer()
	} else {
		cfg.Base, err = config.LoadBase()
	}
	if err != nil {
		return err
	}
	logger, err := config.NewLogger(os.Stderr, cfg.LogLevel)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if os.Args[1] == "migrate" {
		return migrate(ctx, cfg.DatabaseURL, logger)
	}
	pool, err := store.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	httpapi.SetReleaseMode()
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpapi.NewRouter(pool, works.NewService(pool), cfg.PublicMediaBaseURL, logger),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	failures := make(chan error, 1)
	go func() { failures <- server.ListenAndServe() }()
	logger.Info("server listening", "addr", cfg.HTTPAddr)
	select {
	case err := <-failures:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := shutdownServer(shutdownCtx, server, failures); err != nil {
			return err
		}
	}
	logger.Info("server stopped")
	return nil
}

func shutdownServer(ctx context.Context, server *http.Server, failures <-chan error) error {
	if err := server.Shutdown(ctx); err != nil {
		closeErr := server.Close()
		serveErr := <-failures
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		return errors.Join(fmt.Errorf("shutdown HTTP server: %w", err), closeErr, serveErr)
	}
	if err := <-failures; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func migrate(ctx context.Context, databaseURL string, logger *slog.Logger) error {
	pool, err := store.NewPool(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.Migrate(ctx, pool); err != nil {
		return err
	}
	logger.Info("database migrations applied")
	return nil
}
