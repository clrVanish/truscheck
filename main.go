package main

import (
	"log/slog"
	"net/http"
	"os"
)

var listenAndServe = http.ListenAndServe

func run() error {
	config, err := LoadConfig()
	if err != nil {
		logger := NewLogger(slog.LevelError, os.Stdout)
		logger.Error("failed to load configuration", "error", err)
		return err
	}

	logger := NewLogger(config.LogLevel, os.Stdout)
	logger.Info("starting HTTP server", "addr", config.Addr)

	handler := http.HandlerFunc(HealthServer)

	err = listenAndServe(config.Addr, handler)
	if err != nil {
		logger.Error("HTTP server failed", "error", err)
		return err
	}

	return nil
}

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}
