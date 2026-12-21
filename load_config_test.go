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
	t.Setenv(envDBPassword, "test-password")

	for _, key := range []string{
		envDBHost,
		envDBPort,
		envDBName,
		envDBUser,
		envDBSSLMode,
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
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

func TestLoadDBConfig(t *testing.T) {
	tests := []struct {
		name       string
		setEnv     func(t *testing.T)
		wantConfig dbConfig
		wantErr    error
	}{
		{
			name: "default values",
			setEnv: func(t *testing.T) {
				for _, key := range []string{
					envDBHost,
					envDBPort,
					envDBName,
					envDBUser,
					envDBSSLMode,
				} {
					t.Setenv(key, "")
					if err := os.Unsetenv(key); err != nil {
						t.Fatal(err)
					}
				}

				t.Setenv(envDBPassword, "test-password")
			},
			wantConfig: dbConfig{
				Host:     defaultDBHost,
				Port:     defaultDBPort,
				Name:     defaultDBName,
				User:     defaultDBUser,
				Password: "test-password",
				SSLMode:  defaultDBSSLMode,
			},
		},
		{
			name: "custom values",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBHost, "db.example.com")
				t.Setenv(envDBPort, "5433")
				t.Setenv(envDBName, "custom_db")
				t.Setenv(envDBUser, "custom_user")
				t.Setenv(envDBPassword, "custom_password")
				t.Setenv(envDBSSLMode, dbSSLModeRequire)
			},
			wantConfig: dbConfig{
				Host:     "db.example.com",
				Port:     "5433",
				Name:     "custom_db",
				User:     "custom_user",
				Password: "custom_password",
				SSLMode:  dbSSLModeRequire,
			},
		},
		{
			name: "missing password",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "")
				if err := os.Unsetenv(envDBPassword); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: errMissingDBPassword,
		},
		{
			name: "empty password",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "")
			},
			wantErr: errMissingDBPassword,
		},
		{
			name: "invalid ssl mode",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBSSLMode, "bogus")
			},
			wantErr: errInvalidDBSSLMode,
		},
		{
			name: "empty ssl mode",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBSSLMode, "")
			},
			wantErr: errInvalidDBSSLMode,
		},
		{
			name: "empty host",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBHost, "")
			},
			wantErr: errEmptyDBVariable,
		},
		{
			name: "empty port",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBPort, "")
			},
			wantErr: errEmptyDBVariable,
		},
		{
			name: "empty name",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBName, "")
			},
			wantErr: errEmptyDBVariable,
		},
		{
			name: "empty user",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBUser, "")
			},
			wantErr: errEmptyDBVariable,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.setEnv(t)

			gotConfig, err := loadDBConfig()

			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("loadDBConfig() error = %v, want %v", err, tc.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("loadDBConfig() error = %v, want nil", err)
			}

			if gotConfig != tc.wantConfig {
				t.Errorf("loadDBConfig() config = %+v, want %+v", gotConfig, tc.wantConfig)
			}
		})
	}
}
