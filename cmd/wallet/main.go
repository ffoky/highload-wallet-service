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
	"wallet/internal/infrastructure/actor"

	"github.com/jackc/pgx/v5/pgxpool"

	"wallet/internal/application"
	"wallet/internal/config"
	"wallet/internal/infrastructure/postgres"
	transporthttp "wallet/internal/transport/http"
)

const (
	dbPingTimeout   = 5 * time.Second
	shutdownTimeout = 30 * time.Second
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	if err := run(log); err != nil {
		log.Error("startup failed", slog.Any("err", err))
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load("config.env")
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	pool, err := buildPool(cfg.Postgres)
	if err != nil {
		return err
	}
	defer pool.Close()

	repo := postgres.NewWalletRepository(pool)
	ledgerRepo := postgres.NewLedgerRepository(pool)

	var svc transporthttp.WalletService
	var shutdownActor func(ctx context.Context) error

	switch cfg.App.StorageMode {
	case "actor":
		registry := actor.NewRegistry(ledgerRepo, log)
		svc = application.NewWalletActorService(registry)
		shutdownActor = registry.Shutdown
		log.Info("storage mode: actor")
	default:
		svc = application.NewWalletService(repo)
		log.Info("storage mode: default")
	}

	handler := transporthttp.NewHandler(svc)
	router, err := transporthttp.NewRouter(handler, log, cfg.HTTP.RequestTimeout)
	if err != nil {
		return fmt.Errorf("create router: %w", err)
	}

	srv := &http.Server{
		Addr:         cfg.HTTP.Host + ":" + cfg.HTTP.Port,
		Handler:      router,
		ReadTimeout:  cfg.HTTP.ReadTimeout,
		WriteTimeout: cfg.HTTP.WriteTimeout,
		IdleTimeout:  cfg.HTTP.IdleTimeout,
	}

	return serve(srv, log, shutdownActor)
}

func buildPool(cfg config.Postgres) (*pgxpool.Pool, error) {
	poolCfg, err := pgxpool.ParseConfig(cfg.GetConnString())
	if err != nil {
		return nil, fmt.Errorf("parse pool config: %w", err)
	}
	poolCfg.MaxConns = cfg.MaxConns

	pool, err := pgxpool.New(context.Background(), poolCfg.ConnString())
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), dbPingTimeout)
	defer cancel()

	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}

	return pool, nil
}

func serve(srv *http.Server, log *slog.Logger, shutdownActor func(context.Context) error) error {
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Info("server starting", slog.String("addr", srv.Addr))
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-sigCtx.Done():
		log.Info("shutting down")
		stop()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown server: %w", err)
		}

		if shutdownActor != nil {
			if err := shutdownActor(shutdownCtx); err != nil {
				log.Error("actor shutdown failed", slog.Any("err", err))
			}
		}

		return <-errCh
	}
}
