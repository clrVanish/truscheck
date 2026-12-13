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

	tests := []struct {
		name    string
		message string
		want    bool
	}{
		{
			name:    "debug message is not logged",
			message: "debug message",
			want:    false,
		},
		{
			name:    "info message is not logged",
			message: "info message",
			want:    false,
		},
		{
			name:    "warn message is logged",
			message: "warn message",
			want:    true,
		},
		{
			name:    "error message is logged",
			message: "error message",
			want:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotMessage := strings.Contains(got, tc.message)

			if gotMessage != tc.want {
				t.Errorf("message presence = %v, want %v", gotMessage, tc.want)
			}
		})
	}

	if !strings.Contains(got, `"level":"WARN"`) {
		t.Errorf("logger output does not contain WARN level: %s", got)
	}
}
