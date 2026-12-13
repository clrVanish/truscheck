package main

import (
	"io"
	"log/slog"
)

func NewLogger(level slog.Level, output io.Writer) *slog.Logger {
	handler := slog.NewJSONHandler(output, &slog.HandlerOptions{
		Level: level,
	})

	return slog.New(handler)
}
