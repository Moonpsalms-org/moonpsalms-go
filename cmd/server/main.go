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

	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/config"
	"github.com/sayafx/moonpsalms-go/internal/httpapi"
	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/metadata"
	"github.com/sayafx/moonpsalms-go/internal/objstore"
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
	if len(os.Args) < 2 {
		return errors.New(serverUsage)
	}
	command := os.Args[1]
	var admin adminCredentials
	if command == "create-admin" {
		var err error
		admin, err = readAdminCredentials(os.Args[2:], os.Stdin, os.Getenv("ADMIN_PASSWORD"))
		if err != nil {
			return err
		}
	} else if len(os.Args) != 2 || (command != "serve" && command != "migrate") {
		return errors.New(serverUsage)
	}
	var cfg config.Server
	var err error
	if command == "serve" {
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
	if command == "migrate" {
		return migrate(ctx, cfg.DatabaseURL, logger)
	}
	pool, err := store.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if command == "create-admin" {
		if err := auth.NewService(pool).UpsertAdmin(ctx, admin.username, admin.password); err != nil {
			return err
		}
		logger.InfoContext(ctx, "administrator credentials updated")
		return nil
	}
	httpapi.SetReleaseMode()
	objects := objstore.New(objstore.Options{
		Endpoint:        cfg.S3.Endpoint,
		Region:          cfg.S3.Region,
		Bucket:          cfg.S3.Bucket,
		AccessKeyID:     cfg.S3.AccessKeyID,
		SecretAccessKey: cfg.S3.SecretAccessKey,
		UsePathStyle:    cfg.S3.UsePathStyle,
	})
	worksService := works.NewServiceWithObjectDeleter(pool, objects, logger)
	mediaService := media.NewService(worksService, objects, media.NewFetcher(), logger)
	metadataClient := metadata.NewClient(metadata.Options{
		NextMoeAPIKey:      cfg.Metadata.NextMoeAPIKey,
		BangumiAccessToken: cfg.Metadata.BangumiAccessToken,
		BangumiUserAgent:   cfg.Metadata.BangumiUserAgent,
		VNDBAPIToken:       cfg.Metadata.VNDBAPIToken,
	})
	handler, err := httpapi.NewRouter(pool, worksService, auth.NewService(pool), mediaService, worksService, httpapi.RouterOptions{
		PublicMediaBaseURL:  cfg.PublicMediaBaseURL,
		AllowedOrigins:      cfg.AdminAllowedOrigins,
		SessionCookieSecure: cfg.SessionCookieSecure,
		TrustedProxies:      cfg.TrustedProxies,
		MetadataFetcher:     metadataClient,
	}, logger)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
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
