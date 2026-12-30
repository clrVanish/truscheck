package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"truscheck/internal/config"
)

const (
	testLogLevelDebug = "DEBUG"
	testLogLevelInfo  = "INFO"
	testLogLevelWarn  = "WARN"
)

func setConfigEnv(t *testing.T, addr, level string) {
	t.Helper()

	t.Setenv("HTTP_ADDR", addr)
	t.Setenv("LOG_LEVEL", level)
	t.Setenv("DB_PASSWORD", "test-password")

	for _, key := range []string{
		"DB_HOST",
		"DB_PORT",
		"DB_NAME",
		"DB_USER",
		"DB_SSLMODE",
		"CHECKIN_COOLDOWN",
		"WEB_COOKIE_SECURE",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func testOpenDB(ctx context.Context, _ config.DBConfig) (*pgxpool.Pool, error) {
	return pgxpool.New(ctx, "postgres://test:test@localhost:5432/test?sslmode=disable")
}

func TestRunReturnsServerError(t *testing.T) {
	setConfigEnv(t, ":5000", testLogLevelInfo)

	var output bytes.Buffer
	wantErr := errors.New("server failed")

	listen := func(_, _ string) (net.Listener, error) {
		return nil, wantErr
	}

	err := run(context.Background(), listen, testOpenDB, &output)

	if !errors.Is(err, wantErr) {
		t.Fatalf("run() error = %v, want %v", err, wantErr)
	}

	gotOutput := output.String()

	if !strings.Contains(gotOutput, "HTTP server failed") {
		t.Errorf("missing server error message: %s", gotOutput)
	}

	if !strings.Contains(gotOutput, wantErr.Error()) {
		t.Errorf("missing error details: %s", gotOutput)
	}
}

func TestRunUsesConfiguredLogLevel(t *testing.T) {
	setConfigEnv(t, ":5000", testLogLevelWarn)

	var output bytes.Buffer

	listen := func(_, _ string) (net.Listener, error) {
		return nil, errors.New("server failed")
	}

	err := run(context.Background(), listen, testOpenDB, &output)

	if err == nil {
		t.Fatal("run() error = nil, want server error")
	}

	gotOutput := output.String()

	if strings.Contains(gotOutput, "starting HTTP server") {
		t.Errorf("INFO message should not be logged at WARN level: %s", gotOutput)
	}

	if !strings.Contains(gotOutput, "HTTP server failed") {
		t.Errorf("ERROR message should be logged at WARN level: %s", gotOutput)
	}
}

func TestRunDoesNotStartServerWithInvalidConfig(t *testing.T) {
	tests := []struct {
		name     string
		addr     string
		logLevel string
		cooldown string
		wantErr  error
	}{
		{
			name:     "invalid address",
			addr:     "invalid-address",
			logLevel: testLogLevelInfo,
			wantErr:  config.ErrInvalidHTTPAddr,
		},
		{
			name:     "invalid logging level",
			addr:     ":5000",
			logLevel: "INVALID",
			wantErr:  config.ErrInvalidLogLevel,
		},
		{
			name:     "invalid check-in cooldown",
			addr:     ":5000",
			logLevel: testLogLevelInfo,
			cooldown: "abc",
			wantErr:  config.ErrInvalidCheckInCooldown,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setConfigEnv(t, tc.addr, tc.logLevel)

			if tc.cooldown != "" {
				t.Setenv("CHECKIN_COOLDOWN", tc.cooldown)
			}

			var output bytes.Buffer
			listenCalled := false

			listen := func(_, _ string) (net.Listener, error) {
				listenCalled = true
				return nil, nil
			}

			err := run(context.Background(), listen, testOpenDB, &output)

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("run() error = %v, want %v", err, tc.wantErr)
			}

			if listenCalled {
				t.Error("listener should not be created with invalid configuration")
			}

			if !strings.Contains(output.String(), "failed to load configuration") {
				t.Errorf("missing configuration error log: %s", output.String())
			}
		})
	}
}

func TestRunWithContext(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	setConfigEnv(t, listener.Addr().String(), testLogLevelInfo)

	var output bytes.Buffer

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listen := func(_, _ string) (net.Listener, error) {
		return listener, nil
	}

	done := make(chan error, 1)

	go func() {
		done <- run(ctx, listen, testOpenDB, &output)
	}()

	client := &http.Client{Timeout: time.Second}
	url := "http://" + listener.Addr().String() + "/health"

	var resp *http.Response

	for i := 0; i < 50; i++ {
		select {
		case err := <-done:
			t.Fatalf("run() stopped unexpectedly: %v", err)
		default:
		}

		resp, err = client.Get(url)
		if err == nil {
			break
		}

		time.Sleep(20 * time.Millisecond)
	}

	if err != nil {
		t.Fatalf("server did not start: %v", err)
	}
	resp.Body.Close()

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run() error = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not shut down")
	}
}

func TestRunDoesNotStartServerWhenDatabaseConnectionFails(t *testing.T) {
	setConfigEnv(t, ":5000", testLogLevelInfo)

	var output bytes.Buffer

	dbErr := errors.New("database connection failed")

	openDB := func(context.Context, config.DBConfig) (*pgxpool.Pool, error) {
		return nil, dbErr
	}

	listenCalled := false

	listen := func(_, _ string) (net.Listener, error) {
		listenCalled = true
		return nil, nil
	}

	err := run(context.Background(), listen, openDB, &output)

	if !errors.Is(err, dbErr) {
		t.Fatalf("run() error = %v, want %v", err, dbErr)
	}

	if listenCalled {
		t.Error("HTTP server should not start when database connection fails")
	}

	if !strings.Contains(output.String(), "failed to connect to database") {
		t.Errorf("missing database connection error log: %s", output.String())
	}
}

func TestRunLogsDatabaseConnection(t *testing.T) {
	const secret = "secret-marker-password"

	setConfigEnv(t, ":5000", testLogLevelInfo)
	t.Setenv("DB_HOST", "db.example.com")
	t.Setenv("DB_PORT", "5433")
	t.Setenv("DB_NAME", "custom_db")
	t.Setenv("DB_PASSWORD", secret)

	var output bytes.Buffer

	listen := func(_, _ string) (net.Listener, error) {
		return nil, errors.New("listen failed")
	}

	if err := run(context.Background(), listen, testOpenDB, &output); err == nil {
		t.Fatal("run() error = nil, want listen error")
	}

	logs := output.String()

	for _, want := range []string{
		"connected to database",
		"db.example.com",
		"5433",
		"custom_db",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs do not contain %q: %s", want, logs)
		}
	}

	if strings.Contains(logs, secret) {
		t.Errorf("logs must not contain the database password: %s", logs)
	}
}

func TestRunClosesPoolWhenListenFails(t *testing.T) {
	setConfigEnv(t, ":5000", testLogLevelInfo)

	var pool *pgxpool.Pool

	openDB := func(ctx context.Context, cfg config.DBConfig) (*pgxpool.Pool, error) {
		p, err := testOpenDB(ctx, cfg)
		pool = p
		return p, err
	}

	listen := func(_, _ string) (net.Listener, error) {
		return nil, errors.New("listen failed")
	}

	if err := run(context.Background(), listen, openDB, io.Discard); err == nil {
		t.Fatal("run() error = nil, want error")
	}

	if pool == nil {
		t.Fatal("openDB was not called")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	_, err := pool.Acquire(ctx)
	if err == nil {
		t.Fatal("pool.Acquire() error = nil, want error from closed pool")
	}

	if !strings.Contains(err.Error(), "closed pool") {
		t.Errorf("pool.Acquire() error = %v, want closed pool error", err)
	}
}

func TestRunDoesNotLogPasswordWhenDatabaseConnectionFails(t *testing.T) {
	const secret = "secret-marker-password"

	setConfigEnv(t, ":5000", testLogLevelDebug)
	t.Setenv("DB_PASSWORD", secret)

	var output bytes.Buffer

	openDB := func(context.Context, config.DBConfig) (*pgxpool.Pool, error) {
		return nil, errors.New("database connection failed")
	}

	listen := func(_, _ string) (net.Listener, error) {
		return nil, nil
	}

	if err := run(context.Background(), listen, openDB, &output); err == nil {
		t.Fatal("run() error = nil, want database error")
	}

	if strings.Contains(output.String(), secret) {
		t.Errorf("logs must not contain the database password: %s", output.String())
	}
}

func TestNewHTTPServerTimeouts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "pong")
	})

	server := newHTTPServer("127.0.0.1:8080", mux)

	if server.Addr != "127.0.0.1:8080" {
		t.Errorf("Addr = %q, want %q", server.Addr, "127.0.0.1:8080")
	}

	if server.Handler == nil {
		t.Fatal("Handler = nil, want non-nil")
	}

	response := httptest.NewRecorder()
	server.Handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ping", nil))

	if response.Code != http.StatusOK {
		t.Errorf("handler status = %d, want %d", response.Code, http.StatusOK)
	}

	if response.Body.String() != "pong" {
		t.Errorf("handler body = %q, want %q", response.Body.String(), "pong")
	}

	tests := []struct {
		name string
		got  time.Duration
		want time.Duration
	}{
		{name: "ReadHeaderTimeout", got: server.ReadHeaderTimeout, want: 5 * time.Second},
		{name: "ReadTimeout", got: server.ReadTimeout, want: 15 * time.Second},
		{name: "WriteTimeout", got: server.WriteTimeout, want: 15 * time.Second},
		{name: "IdleTimeout", got: server.IdleTimeout, want: 60 * time.Second},
	}

	for _, tc := range tests {
		if tc.got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}
