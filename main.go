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
)

const shutdownTimeout = 5 * time.Second

// run loads configuration, initializes logging and starts the HTTP server.
func run(
	ctx context.Context,
	listen func(string, string) (net.Listener, error),
	output io.Writer,
) error {
	config, err := loadConfig()
	if err != nil {
		logger := NewLogger(slog.LevelError, output)
		logger.Error("failed to load configuration", "error", err)
		return err
	}

	logger := NewLogger(*config.LogLevel, output)
	handler := newHandler()

	listener, err := listen("tcp", config.Addr)
	if err != nil {
		logger.Error("HTTP server failed", "error", err)
		return err
	}

	server := &http.Server{
		Addr:    config.Addr,
		Handler: handler,
	}

	logger.Info("starting HTTP server", "addr", config.Addr)

	return runServer(ctx, server, listener, shutdownTimeout, logger)
}

func main() {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	if err := run(ctx, net.Listen, os.Stdout); err != nil {
		os.Exit(1)
	}
}
