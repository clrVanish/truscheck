package main

import (
	"errors"
	"log/slog"
	"os"
	"testing"
)

func setConfigEnv(t *testing.T, addr, level string) {
	t.Helper()

	t.Setenv(envHTTPAddr, addr)
	t.Setenv(envLogLevel, level)
}

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name     string
		addr     string
		unset    bool
		wantAddr string
		wantErr  bool
	}{
		{
			name:     "valid address",
			addr:     "127.0.0.1:8080",
			wantAddr: "127.0.0.1:8080",
		},
		{
			name:     "default address",
			unset:    true,
			wantAddr: defaultHTTPAddr,
		},
		{
			name:    "empty address",
			addr:    "",
			wantErr: true,
		},
		{
			name:    "address without port",
			addr:    "127.0.0.1",
			wantErr: true,
		},
		{
			name:    "port is not a number",
			addr:    ":abc",
			wantErr: true,
		},
		{
			name:    "zero port",
			addr:    ":0",
			wantErr: true,
		},
		{
			name:     "minimum port",
			addr:     ":1",
			wantAddr: ":1",
		},
		{
			name:     "maximum port",
			addr:     ":65535",
			wantAddr: ":65535",
		},
		{
			name:    "port exceeds maximum",
			addr:    ":65536",
			wantErr: true,
		},
		{
			name:    "port with plus sign",
			addr:    ":+80",
			wantErr: true,
		},
		{
			name:    "negative port",
			addr:    ":-80",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setConfigEnv(t, tc.addr, logLevelInfo)

			if tc.unset {
				if err := os.Unsetenv(envHTTPAddr); err != nil {
					t.Fatal(err)
				}
			}

			gotConfig, err := loadConfig()

			if tc.wantErr {
				if !errors.Is(err, errInvalidHTTPAddr) {
					t.Fatalf("loadConfig() error = %v, want %v", err, errInvalidHTTPAddr)
				}

				if gotConfig != (config{}) {
					t.Fatalf("loadConfig() config = %+v, want empty config", gotConfig)
				}

				return
			}

			if err != nil {
				t.Fatalf("loadConfig() error = %v, want nil", err)
			}

			if gotConfig.Addr != tc.wantAddr {
				t.Errorf("loadConfig() address = %q, want %q", gotConfig.Addr, tc.wantAddr)
			}

			if gotConfig.LogLevel == nil {
				t.Fatal("loadConfig() LogLevel = nil, want non-nil")
			}
		})
	}
}

func TestLoadConfigLogLevel(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		unset     bool
		wantLevel slog.Level
		wantErr   bool
	}{
		{
			name:      "default log level",
			unset:     true,
			wantLevel: defaultLogLevel,
		},
		{
			name:      "debug level",
			value:     logLevelDebug,
			wantLevel: slog.LevelDebug,
		},
		{
			name:      "info level",
			value:     logLevelInfo,
			wantLevel: slog.LevelInfo,
		},
		{
			name:      "warn level",
			value:     logLevelWarn,
			wantLevel: slog.LevelWarn,
		},
		{
			name:      "error level",
			value:     logLevelError,
			wantLevel: slog.LevelError,
		},
		{
			name:    "empty level",
			value:   "",
			wantErr: true,
		},
		{
			name:    "unsupported level",
			value:   "TRACE",
			wantErr: true,
		},
		{
			name:    "mixed case level",
			value:   "Debug",
			wantErr: true,
		},
		{
			name:    "lowercase level",
			value:   "debug",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setConfigEnv(t, defaultHTTPAddr, tc.value)

			if tc.unset {
				if err := os.Unsetenv(envLogLevel); err != nil {
					t.Fatal(err)
				}
			}

			gotConfig, err := loadConfig()

			if tc.wantErr {
				if !errors.Is(err, errInvalidLogLevel) {
					t.Fatalf("loadConfig() error = %v, want %v", err, errInvalidLogLevel)
				}

				if gotConfig != (config{}) {
					t.Fatalf("loadConfig() config = %+v, want empty config", gotConfig)
				}

				return
			}

			if err != nil {
				t.Fatalf("loadConfig() error = %v, want nil", err)
			}

			if gotConfig.LogLevel == nil {
				t.Fatal("loadConfig() LogLevel = nil, want non-nil")
			}

			if *gotConfig.LogLevel != tc.wantLevel {
				t.Errorf("loadConfig() LogLevel = %s, want %s", *gotConfig.LogLevel, tc.wantLevel)
			}
		})
	}
}
