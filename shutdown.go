package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

func runServer(
	ctx context.Context,
	server *http.Server,
	listener net.Listener,
	shutdownTimeout time.Duration,
	logger *slog.Logger,
) error {
	done := make(chan error, 1)

	go func() {
		done <- server.Serve(listener)
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutting down HTTP server")

		shutdownCtx, cancel := context.WithTimeout(
			context.Background(),
			shutdownTimeout,
		)
		defer cancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error("HTTP server shutdown failed", "error", err)

			closeErr := server.Close()
			if closeErr != nil {
				return errors.Join(err, closeErr)
			}

			return err
		}

		err := <-done
		if errors.Is(err, http.ErrServerClosed) {
			logger.Info("HTTP server stopped")
			return nil
		}

		return err

	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}

		return err
	}
}
