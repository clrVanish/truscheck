package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRunReturnsServerError(t *testing.T) {
	setConfigEnv(t, ":5000", logLevelInfo)

	var output bytes.Buffer
	wantErr := errors.New("server failed")

	listen := func(_, _ string) (net.Listener, error) {
		return nil, wantErr
	}

	err := run(context.Background(), listen, &output)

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

	err := run(context.Background(), listen, &output)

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
			listenCalled := false

			listen := func(_, _ string) (net.Listener, error) {
				listenCalled = true
				return nil, nil
			}

			err := run(context.Background(), listen, &output)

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
		done <- run(ctx, listen, &output)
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
