package config

import (
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"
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
		envCheckInCooldown,
		envWebCookieSecure,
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
			wantAddr: DefaultHTTPAddr,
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

			gotConfig, err := Load()

			if tc.wantErr {
				if !errors.Is(err, ErrInvalidHTTPAddr) {
					t.Fatalf("Load() error = %v, want %v", err, ErrInvalidHTTPAddr)
				}

				if gotConfig != (Config{}) {
					t.Fatalf("Load() config = %+v, want empty config", gotConfig)
				}

				return
			}

			if err != nil {
				t.Fatalf("Load() error = %v, want nil", err)
			}

			if gotConfig.Addr != tc.wantAddr {
				t.Errorf("Load() address = %q, want %q", gotConfig.Addr, tc.wantAddr)
			}

			if gotConfig.LogLevel == nil {
				t.Fatal("Load() LogLevel = nil, want non-nil")
			}
		})
	}
}

func TestLoadConfigWebCookieSecure(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		unset   bool
		want    bool
		wantErr bool
	}{
		{name: "default secure", unset: true, want: true},
		{name: "explicit true", value: "true", want: true},
		{name: "explicit false", value: "false", want: false},
		{name: "empty", value: "", wantErr: true},
		{name: "uppercase", value: "TRUE", wantErr: true},
		{name: "number", value: "1", wantErr: true},
		{name: "word", value: "yes", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setConfigEnv(t, ":5000", logLevelInfo)

			if tc.unset {
				if err := os.Unsetenv(envWebCookieSecure); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv(envWebCookieSecure, tc.value)
			}

			gotConfig, err := Load()

			if tc.wantErr {
				if !errors.Is(err, ErrInvalidWebCookieSecure) {
					t.Fatalf("Load() error = %v, want %v", err, ErrInvalidWebCookieSecure)
				}

				if gotConfig != (Config{}) {
					t.Fatalf("Load() config = %+v, want empty config", gotConfig)
				}

				return
			}

			if err != nil {
				t.Fatalf("Load() error = %v, want nil", err)
			}

			if gotConfig.WebCookieSecure != tc.want {
				t.Errorf("Load() WebCookieSecure = %v, want %v", gotConfig.WebCookieSecure, tc.want)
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
			wantLevel: DefaultLogLevel,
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
			setConfigEnv(t, DefaultHTTPAddr, tc.value)

			if tc.unset {
				if err := os.Unsetenv(envLogLevel); err != nil {
					t.Fatal(err)
				}
			}

			gotConfig, err := Load()

			if tc.wantErr {
				if !errors.Is(err, ErrInvalidLogLevel) {
					t.Fatalf("Load() error = %v, want %v", err, ErrInvalidLogLevel)
				}

				if gotConfig != (Config{}) {
					t.Fatalf("Load() config = %+v, want empty config", gotConfig)
				}

				return
			}

			if err != nil {
				t.Fatalf("Load() error = %v, want nil", err)
			}

			if gotConfig.LogLevel == nil {
				t.Fatal("Load() LogLevel = nil, want non-nil")
			}

			if *gotConfig.LogLevel != tc.wantLevel {
				t.Errorf("Load() LogLevel = %s, want %s", *gotConfig.LogLevel, tc.wantLevel)
			}
		})
	}
}

func TestLoadConfigCheckInCooldown(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		unset   bool
		want    time.Duration
		wantErr bool
	}{
		{
			name:  "default cooldown",
			unset: true,
			want:  DefaultCheckInCooldown,
		},
		{
			name:  "thirty seconds",
			value: "30s",
			want:  30 * time.Second,
		},
		{
			name:  "fifteen minutes",
			value: "15m",
			want:  15 * time.Minute,
		},
		{
			name:  "one hour",
			value: "1h",
			want:  time.Hour,
		},
		{
			name:  "two hours",
			value: "2h",
			want:  2 * time.Hour,
		},
		{
			name:  "composite hours and minutes",
			value: "1h30m",
			want:  90 * time.Minute,
		},
		{
			name:  "composite hours minutes seconds",
			value: "1h30m15s",
			want:  90*time.Minute + 15*time.Second,
		},
		{
			name:    "empty value",
			value:   "",
			wantErr: true,
		},
		{
			name:    "zero without unit",
			value:   "0",
			wantErr: true,
		},
		{
			name:    "zero seconds",
			value:   "0s",
			wantErr: true,
		},
		{
			name:    "negative hours",
			value:   "-1h",
			wantErr: true,
		},
		{
			name:    "plus sign",
			value:   "+1h",
			wantErr: true,
		},
		{
			name:    "number without unit",
			value:   "1",
			wantErr: true,
		},
		{
			name:    "arbitrary string",
			value:   "abc",
			wantErr: true,
		},
		{
			name:    "milliseconds",
			value:   "500ms",
			wantErr: true,
		},
		{
			name:    "microseconds",
			value:   "1us",
			wantErr: true,
		},
		{
			name:    "nanoseconds",
			value:   "1ns",
			wantErr: true,
		},
		{
			name:    "days",
			value:   "1d",
			wantErr: true,
		},
		{
			name:    "fractional hours",
			value:   "1.5h",
			wantErr: true,
		},
		{
			name:    "uppercase hours",
			value:   "1H",
			wantErr: true,
		},
		{
			name:    "space between parts",
			value:   "1h 30m",
			wantErr: true,
		},
		{
			name:    "leading space",
			value:   " 1h",
			wantErr: true,
		},
		{
			name:    "trailing space",
			value:   "1h ",
			wantErr: true,
		},
		{
			name:    "trailing unit without number",
			value:   "1h30",
			wantErr: true,
		},
		{
			name:    "unit only seconds",
			value:   "s",
			wantErr: true,
		},
		{
			name:    "unit only hours",
			value:   "h",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setConfigEnv(t, DefaultHTTPAddr, logLevelInfo)

			if tc.unset {
				if err := os.Unsetenv(envCheckInCooldown); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv(envCheckInCooldown, tc.value)
			}

			gotConfig, err := Load()

			if tc.wantErr {
				if !errors.Is(err, ErrInvalidCheckInCooldown) {
					t.Fatalf("Load() error = %v, want %v", err, ErrInvalidCheckInCooldown)
				}

				if gotConfig != (Config{}) {
					t.Fatalf("Load() config = %+v, want empty config", gotConfig)
				}

				return
			}

			if err != nil {
				t.Fatalf("Load() error = %v, want nil", err)
			}

			if gotConfig.CheckInCooldown != tc.want {
				t.Errorf("Load() CheckInCooldown = %s, want %s", gotConfig.CheckInCooldown, tc.want)
			}
		})
	}
}

func TestLoadDBConfig(t *testing.T) {
	tests := []struct {
		name       string
		setEnv     func(t *testing.T)
		wantConfig DBConfig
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
			wantConfig: DBConfig{
				Host:     DefaultDBHost,
				Port:     DefaultDBPort,
				Name:     DefaultDBName,
				User:     DefaultDBUser,
				Password: "test-password",
				SSLMode:  DefaultDBSSLMode,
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
			wantConfig: DBConfig{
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
			wantErr: ErrMissingDBPassword,
		},
		{
			name: "empty password",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "")
			},
			wantErr: ErrMissingDBPassword,
		},
		{
			name: "invalid ssl mode",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBSSLMode, "bogus")
			},
			wantErr: ErrInvalidDBSSLMode,
		},
		{
			name: "empty ssl mode",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBSSLMode, "")
			},
			wantErr: ErrInvalidDBSSLMode,
		},
		{
			name: "empty host",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBHost, "")
			},
			wantErr: ErrEmptyDBVariable,
		},
		{
			name: "empty port",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBPort, "")
			},
			wantErr: ErrEmptyDBVariable,
		},
		{
			name: "empty name",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBName, "")
			},
			wantErr: ErrEmptyDBVariable,
		},
		{
			name: "empty user",
			setEnv: func(t *testing.T) {
				t.Setenv(envDBPassword, "test-password")
				t.Setenv(envDBUser, "")
			},
			wantErr: ErrEmptyDBVariable,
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
