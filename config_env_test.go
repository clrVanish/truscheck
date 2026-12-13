package main

import (
	"log/slog"
	"os"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name         string
		envValueAddr string
		unsetEnv     bool
		wantAddr     string
		wantErr      string
	}{
		{name: "Valid address", envValueAddr: "127.0.0.1:8080", wantAddr: "127.0.0.1:8080"},
		{name: "Environment variable is absent", unsetEnv: true, wantAddr: ":5000"},
		{name: "Empty address", envValueAddr: "", wantErr: errInvalidHTTPAddr},
		{name: "Address without port", envValueAddr: "127.0.0.1", wantAddr: "", wantErr: errInvalidHTTPAddr},
		{name: "Port is not a number", envValueAddr: ":abc", wantAddr: "", wantErr: errInvalidHTTPAddr},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envHTTPAddr, tc.envValueAddr)
			t.Setenv(envLogLevel, "INFO")

			if tc.unsetEnv {
				if err := os.Unsetenv(envHTTPAddr); err != nil {
					t.Fatalf("failed to unset environment variable: %v", err)
				}
			}

			config, gotErr := LoadConfig()
			gotAddr := config.Addr

			if tc.wantErr == "" {
				if gotErr != nil {
					t.Fatalf("unexpected error: %v", gotErr)
				}
			} else {
				if gotErr == nil {
					t.Fatalf("expected error, got nil")
				}
				if gotErr.Error() != tc.wantErr {
					t.Fatalf("got %s, want %s", gotErr, tc.wantErr)
				}
			}

			if gotAddr != tc.wantAddr {
				t.Fatalf("got %s, want %s", gotAddr, tc.wantAddr)
			}
		})
	}
}

func TestLoadConfigLogLevel(t *testing.T) {
	tests := []struct {
		name         string
		envLog       string
		envValueAddr string
		unsetEnv     bool
		wantLogLevel slog.Level
		wantErr      string
	}{
		{name: "Переменная отсутствует", envValueAddr: "127.0.0.1:8080", unsetEnv: true, wantLogLevel: slog.LevelInfo},
		{name: "DEBUG", envValueAddr: "127.0.0.1:8080", envLog: "DEBUG", wantLogLevel: slog.LevelDebug},
		{name: "INFO", envValueAddr: "127.0.0.1:8080", envLog: "INFO", wantLogLevel: slog.LevelInfo},
		{name: "WARN", envValueAddr: "127.0.0.1:8080", envLog: "WARN", wantLogLevel: slog.LevelWarn},
		{name: "ERROR", envValueAddr: "127.0.0.1:8080", envLog: "ERROR", wantLogLevel: slog.LevelError},
		{name: "Пустое значение", envValueAddr: "127.0.0.1:8080", envLog: "", wantErr: "Incorrect logging level"},
		{name: "TRACE", envValueAddr: "127.0.0.1:8080", envLog: "TRACE", wantErr: "Incorrect logging level"},
		{name: "Debug", envValueAddr: "127.0.0.1:8080", envLog: "Debug", wantErr: "Incorrect logging level"},
		{name: "debug", envValueAddr: "127.0.0.1:8080", envLog: "debug", wantErr: "Incorrect logging level"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envHTTPAddr, tc.envValueAddr)
			t.Setenv(envLogLevel, tc.envLog)

			if tc.unsetEnv {
				if err := os.Unsetenv(envLogLevel); err != nil {
					t.Fatalf("failed to unset environment variable: %v", err)
				}
			}

			config, gotErr := LoadConfig()
			gotLogLevel := config.LogLevel

			if tc.wantErr == "" {
				if gotErr != nil {
					t.Fatalf("unexpected error: %v", gotErr)
				}
			} else {
				if gotErr == nil {
					t.Fatalf("expected error, got nil")
				}
				if gotErr.Error() != tc.wantErr {
					t.Fatalf("got %s, want %s", gotErr, tc.wantErr)
				}
				if config != (Config{}) {
					t.Fatalf("expected empty config, got %+v", config)
				}
			}

			if gotLogLevel != tc.wantLogLevel {
				t.Fatalf("got %s, want %s", gotLogLevel, tc.wantLogLevel)

			}
		})
	}
}
