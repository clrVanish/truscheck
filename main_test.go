package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	wantAddr := "127.0.0.1:5000"
	var gotAddr string

	originalListenAndServe := listenAndServe

	defer func() {
		listenAndServe = originalListenAndServe
	}()

	listenAndServe = func(addr string, _ http.Handler) error {
		gotAddr = addr
		return nil
	}

	t.Setenv(envHTTPAddr, wantAddr)

	err := run()

	if err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	if gotAddr != wantAddr {
		t.Errorf("listenAndServe() address = %q, want %q", gotAddr, wantAddr)
	}
}

func TestRunReturnsListenAndServeError(t *testing.T) {
	wantErr := errors.New("server failed")

	originalListenAndServe := listenAndServe
	defer func() {
		listenAndServe = originalListenAndServe
	}()

	listenAndServe = func(_ string, _ http.Handler) error {
		return wantErr
	}

	t.Setenv(envHTTPAddr, "127.0.0.1:5000")

	err := run()

	if !errors.Is(err, wantErr) {
		t.Fatalf("run() error = %v, want %v", err, wantErr)
	}

}

func TestRunReturnsServerError(t *testing.T) {
	wantErr := errors.New("server error")

	originalListenAndServe := listenAndServe
	defer func() {
		listenAndServe = originalListenAndServe
	}()

	listenAndServe = func(_ string, _ http.Handler) error {
		return wantErr
	}

	err := run()

	if !errors.Is(err, wantErr) {
		t.Errorf("run() error = %v, want %v", err, wantErr)
	}
}

func TestRunLogsServerError(t *testing.T) {
	wantErr := errors.New("server error")

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()

	originalStdout := os.Stdout
	os.Stdout = writer
	defer func() {
		os.Stdout = originalStdout
	}()

	originalListenAndServe := listenAndServe
	defer func() {
		listenAndServe = originalListenAndServe
	}()

	listenAndServe = func(_ string, _ http.Handler) error {
		return wantErr
	}

	t.Setenv(envHTTPAddr, ":5000")

	run()

	writer.Close()

	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(output), "HTTP server failed") {
		t.Errorf("log does not contain server error message: %s", output)
	}

	if !strings.Contains(string(output), "server error") {
		t.Errorf("log does not contain error details: %s", output)
	}
}

func TestRunLogsServerStart(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	originalStdout := os.Stdout
	os.Stdout = writer
	defer func() {
		os.Stdout = originalStdout
	}()

	originalListenAndServe := listenAndServe
	defer func() {
		listenAndServe = originalListenAndServe
	}()

	listenAndServe = func(_ string, _ http.Handler) error {
		return nil
	}

	wantAddr := "127.0.0.1:5000"
	t.Setenv(envHTTPAddr, wantAddr)

	err = run()
	if err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	writer.Close()

	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}

	got := string(output)

	if !strings.Contains(got, "starting HTTP server") {
		t.Errorf("log does not contain startup message: %s", got)
	}

	if !strings.Contains(got, wantAddr) {
		t.Errorf("log does not contain server address: %s", got)
	}
}

func TestRunUsesConfiguredLogLevel(t *testing.T) {
	var output bytes.Buffer

	originalStdout := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	defer func() {
		os.Stdout = originalStdout
		reader.Close()
		writer.Close()
	}()

	originalListenAndServe := listenAndServe
	defer func() {
		listenAndServe = originalListenAndServe
	}()

	listenAndServe = func(_ string, _ http.Handler) error {
		return nil
	}

	t.Setenv(envHTTPAddr, ":5000")
	t.Setenv(envLogLevel, "WARN")

	err = run()
	if err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	writer.Close()

	_, err = io.Copy(&output, reader)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(output.String(), "starting HTTP server") {
		t.Errorf("INFO message should not be logged at WARN level: %s", output.String())
	}
}

func TestRunDoesNotStartServerWithInvalidConfig(t *testing.T) {
	originalListenAndServe := listenAndServe
	defer func() {
		listenAndServe = originalListenAndServe
	}()

	serverStarted := false

	listenAndServe = func(_ string, _ http.Handler) error {
		serverStarted = true
		return nil
	}

	t.Setenv(envLogLevel, "INVALID")

	err := run()

	if err == nil {
		t.Fatal("run() error = nil, want config error")
	}

	if serverStarted {
		t.Error("server should not start with invalid config")
	}
}

func TestRunDoesNotStartServerWithInvalidAddress(t *testing.T) {
	originalListenAndServe := listenAndServe
	defer func() {
		listenAndServe = originalListenAndServe
	}()

	serverStarted := false

	listenAndServe = func(_ string, _ http.Handler) error {
		serverStarted = true
		return nil
	}

	t.Setenv(envHTTPAddr, "invalid-address")

	err := run()

	if err == nil {
		t.Fatal("run() error = nil, want config error")
	}

	if serverStarted {
		t.Error("server should not start with invalid address")
	}
}
