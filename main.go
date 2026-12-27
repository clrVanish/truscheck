package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	shutdownTimeout  = 5 * time.Second
	dbConnectTimeout = 5 * time.Second
)

func run(
	ctx context.Context,
	listen func(string, string) (net.Listener, error),
	openDB func(context.Context, dbConfig) (*pgxpool.Pool, error),
	output io.Writer,
) error {
	cfg, err := loadConfig()
	if err != nil {
		logger := NewLogger(slog.LevelError, output)
		logger.Error("failed to load configuration", "error", err)
		return err
	}

	logger := NewLogger(*cfg.LogLevel, output)

	dbCtx, cancel := context.WithTimeout(ctx, dbConnectTimeout)
	pool, err := openDB(dbCtx, cfg.DB)
	cancel()

	if err != nil {
		logger.Error("failed to connect to database", "error", err)
		return err
	}
	defer pool.Close()

	logger.Info("connected to database",
		"host", cfg.DB.Host,
		"port", cfg.DB.Port,
		"name", cfg.DB.Name,
	)

	handler := newHandler(pool, cfg.CheckInCooldown, logger)

	listener, err := listen("tcp", cfg.Addr)
	if err != nil {
		logger.Error("HTTP server failed", "error", err)
		return err
	}

	server := &http.Server{
		Addr:    cfg.Addr,
		Handler: handler,
	}

	logger.Info("starting HTTP server", "addr", cfg.Addr)

	return runServer(ctx, server, listener, shutdownTimeout, logger)
}

func main() {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	if err := run(ctx, net.Listen, newDBPool, os.Stdout); err != nil {
		os.Exit(1)
	}
}
