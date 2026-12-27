package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testOpenDB(ctx context.Context, _ dbConfig) (*pgxpool.Pool, error) {
	return pgxpool.New(ctx, "postgres://test:test@localhost:5432/test?sslmode=disable")
}

func TestRunReturnsServerError(t *testing.T) {
	setConfigEnv(t, ":5000", logLevelInfo)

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
	setConfigEnv(t, ":5000", logLevelWarn)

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
			logLevel: logLevelInfo,
			wantErr:  errInvalidHTTPAddr,
		},
		{
			name:     "invalid logging level",
			addr:     ":5000",
			logLevel: "INVALID",
			wantErr:  errInvalidLogLevel,
		},
		{
			name:     "invalid check-in cooldown",
			addr:     ":5000",
			logLevel: logLevelInfo,
			cooldown: "abc",
			wantErr:  errInvalidCheckInCooldown,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setConfigEnv(t, tc.addr, tc.logLevel)

			if tc.cooldown != "" {
				t.Setenv(envCheckInCooldown, tc.cooldown)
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

	setConfigEnv(t, listener.Addr().String(), logLevelInfo)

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
	url := "http://" + listener.Addr().String() + healthPath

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
	setConfigEnv(t, ":5000", logLevelInfo)

	var output bytes.Buffer

	dbErr := errors.New("database connection failed")

	openDB := func(context.Context, dbConfig) (*pgxpool.Pool, error) {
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

	setConfigEnv(t, ":5000", logLevelInfo)
	t.Setenv(envDBHost, "db.example.com")
	t.Setenv(envDBPort, "5433")
	t.Setenv(envDBName, "custom_db")
	t.Setenv(envDBPassword, secret)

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
	setConfigEnv(t, ":5000", logLevelInfo)

	var pool *pgxpool.Pool

	openDB := func(ctx context.Context, cfg dbConfig) (*pgxpool.Pool, error) {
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

	setConfigEnv(t, ":5000", logLevelDebug)
	t.Setenv(envDBPassword, secret)

	var output bytes.Buffer

	openDB := func(context.Context, dbConfig) (*pgxpool.Pool, error) {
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
