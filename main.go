package main

import (
	"io"
	"log/slog"
	"net/http"
	"os"
)

// run loads configuration, initializes logging and starts the HTTP server.
func run(startServer func(string, http.Handler) error, output io.Writer) error {
	config, err := loadConfig()
	if err != nil {
		logger := NewLogger(slog.LevelError, output)
		logger.Error("failed to load configuration", "error", err)

		return err
	}

	logger := NewLogger(*config.LogLevel, output)

	handler := newHandler()

	logger.Info("starting HTTP server", "addr", config.Addr)

	if err := startServer(config.Addr, handler); err != nil {
		logger.Error("HTTP server failed", "error", err)

		return err
	}

	return nil
}

func main() {
	if err := run(http.ListenAndServe, os.Stdout); err != nil {
		os.Exit(1)
	}
}
