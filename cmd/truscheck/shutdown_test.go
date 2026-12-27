package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"truscheck/internal/api"
	"truscheck/internal/config"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestRunServerShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	server := &http.Server{
		Handler: api.NewHandler(nil, config.DefaultCheckInCooldown, discardLogger()),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- runServer(ctx, server, listener, time.Second, logger)
	}()

	client := &http.Client{
		Timeout: time.Second,
	}

	resp, err := client.Get("http://" + listener.Addr().String() + "/health")
	if err != nil {
		t.Fatalf("server did not start: %v", err)
	}
	resp.Body.Close()

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected graceful shutdown, got: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not shut down in time")
	}
}

func TestRunServerWaitsForActiveRequest(t *testing.T) {
	requestStarted := make(chan struct{})
	finishRequest := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)
		<-finishRequest
		_, _ = io.WriteString(w, "finished")
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	server := &http.Server{Handler: handler}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- runServer(ctx, server, listener, 2*time.Second, logger)
	}()

	client := &http.Client{Timeout: 3 * time.Second}

	response := make(chan error, 1)

	go func() {
		resp, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			response <- err
			return
		}
		defer resp.Body.Close()

		response <- nil
	}()

	<-requestStarted

	cancel()

	select {
	case err := <-done:
		t.Fatalf("server stopped before active request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(finishRequest)

	if err := <-response; err != nil {
		t.Fatalf("request failed: %v", err)
	}

	if err := <-done; err != nil {
		t.Fatalf("server shutdown failed: %v", err)
	}
}

func TestRunServerShutdownTimeout(t *testing.T) {
	requestStarted := make(chan struct{})
	finishRequest := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)
		<-finishRequest
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	server := &http.Server{Handler: handler}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- runServer(ctx, server, listener, 100*time.Millisecond, logger)
	}()

	go func() {
		_, _ = http.Get("http://" + listener.Addr().String())
	}()

	<-requestStarted
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected shutdown timeout error")
		}
	case <-time.After(time.Second):
		t.Fatal("server did not stop after shutdown timeout")
	}

	close(finishRequest)
}

func TestRunServerLogsShutdown(t *testing.T) {
	var output bytes.Buffer
	logger := NewLogger(slog.LevelInfo, &output)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	server := &http.Server{Handler: api.NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() {
		done <- runServer(ctx, server, listener, time.Second, logger)
	}()

	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get("http://" + listener.Addr().String() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	cancel()

	if err := <-done; err != nil {
		t.Fatalf("server shutdown failed: %v", err)
	}

	logs := output.String()

	if strings.Contains(logs, `"level":"ERROR"`) {
		t.Error("graceful shutdown should not log an error")
	}

	if !strings.Contains(logs, "shutting down HTTP server") {
		t.Error("missing shutdown start log")
	}

	if !strings.Contains(logs, "HTTP server stopped") {
		t.Error("missing shutdown completion log")
	}
}

func TestRunServerLogsShutdownTimeout(t *testing.T) {
	var output bytes.Buffer
	logger := NewLogger(slog.LevelError, &output)

	requestStarted := make(chan struct{})
	finishRequest := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)
		<-finishRequest
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	server := &http.Server{Handler: handler}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- runServer(ctx, server, listener, 100*time.Millisecond, logger)
	}()

	go func() {
		_, _ = http.Get("http://" + listener.Addr().String())
	}()

	<-requestStarted
	cancel()

	if err := <-done; err == nil {
		t.Fatal("expected shutdown timeout error")
	}

	close(finishRequest)

	logs := output.String()

	if !strings.Contains(logs, "HTTP server shutdown failed") {
		t.Error("missing shutdown error log")
	}
}
