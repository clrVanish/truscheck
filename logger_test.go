package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestNewLogger(t *testing.T) {
	var output bytes.Buffer

	logger := NewLogger(slog.LevelWarn, &output)

	logger.Debug("debug message")
	logger.Info("info message")
	logger.Warn("warn message")
	logger.Error("error message")

	got := output.String()

	if strings.Contains(got, "debug message") {
		t.Error("DEBUG message should not be logged")
	}

	if strings.Contains(got, "info message") {
		t.Error("INFO message should not be logged")
	}

	if !strings.Contains(got, "warn message") {
		t.Error("WARN message should be logged")
	}

	if !strings.Contains(got, "error message") {
		t.Error("ERROR message should be logged")
	}
}