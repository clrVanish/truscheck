package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	setConfigEnv(t, "127.0.0.1:5000", logLevelInfo)

	var output bytes.Buffer

	wantAddr := "127.0.0.1:5000"
	serverStarted := false

	startServer := func(addr string, handler http.Handler) error {
		serverStarted = true

		if addr != wantAddr {
			t.Errorf("startServer() address = %q, want %q", addr, wantAddr)
		}

		request := httptest.NewRequest(http.MethodGet, healthPath, nil)
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Errorf("handler status = %d, want %d", response.Code, http.StatusOK)
		}

		if response.Body.String() != "ok" {
			t.Errorf("handler body = %q, want %q", response.Body.String(), "ok")
		}

		return nil
	}

	err := run(startServer, &output)

	if err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	if !serverStarted {
		t.Error("run() did not start server")
	}

	gotOutput := output.String()

	if !strings.Contains(gotOutput, "starting HTTP server") {
		t.Errorf("run() output does not contain startup message: %s", gotOutput)
	}

	if !strings.Contains(gotOutput, wantAddr) {
		t.Errorf("run() output does not contain server address: %s", gotOutput)
	}
}

func TestRunReturnsServerError(t *testing.T) {
	setConfigEnv(t, ":5000", logLevelInfo)

	var output bytes.Buffer

	wantErr := errors.New("server failed")

	startServer := func(_ string, _ http.Handler) error {
		return wantErr
	}

	err := run(startServer, &output)

	if !errors.Is(err, wantErr) {
		t.Fatalf("run() error = %v, want %v", err, wantErr)
	}

	gotOutput := output.String()

	if !strings.Contains(gotOutput, "HTTP server failed") {
		t.Errorf("run() output does not contain server error message: %s", gotOutput)
	}

	if !strings.Contains(gotOutput, wantErr.Error()) {
		t.Errorf("run() output does not contain error details: %s", gotOutput)
	}
}

func TestRunUsesConfiguredLogLevel(t *testing.T) {
	setConfigEnv(t, ":5000", logLevelWarn)

	var output bytes.Buffer

	startServer := func(_ string, _ http.Handler) error {
		return errors.New("server failed")
	}

	err := run(startServer, &output)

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
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setConfigEnv(t, tc.addr, tc.logLevel)

			var output bytes.Buffer

			serverStarted := false

			startServer := func(_ string, _ http.Handler) error {
				serverStarted = true
				return nil
			}

			err := run(startServer, &output)

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("run() error = %v, want %v", err, tc.wantErr)
			}

			if serverStarted {
				t.Error("server should not start with invalid configuration")
			}

			if !strings.Contains(output.String(), "failed to load configuration") {
				t.Errorf("run() output does not contain configuration error: %s", output.String())
			}
		})
	}
}
