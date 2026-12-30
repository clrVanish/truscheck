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

	"truscheck/internal/api"
	"truscheck/internal/config"
	"truscheck/internal/db"
	"truscheck/internal/web"
)

const (
	shutdownTimeout  = 5 * time.Second
	dbConnectTimeout = 5 * time.Second

	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeout      = 15 * time.Second
	idleTimeout       = 60 * time.Second
)

func run(
	ctx context.Context,
	listen func(string, string) (net.Listener, error),
	openDB func(context.Context, config.DBConfig) (*pgxpool.Pool, error),
	output io.Writer,
) error {
	cfg, err := config.Load()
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

	apiHandler := api.NewHandler(pool, cfg.CheckInCooldown, logger)
	handler := web.NewHandler(apiHandler, cfg.WebCookieSecure, logger)

	listener, err := listen("tcp", cfg.Addr)
	if err != nil {
		logger.Error("HTTP server failed", "error", err)
		return err
	}

	server := newHTTPServer(cfg.Addr, handler)

	logger.Info("starting HTTP server", "addr", cfg.Addr)

	return runServer(ctx, server, listener, shutdownTimeout, logger)
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
}

func main() {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	if err := run(ctx, net.Listen, db.NewPool, os.Stdout); err != nil {
		os.Exit(1)
	}
}
