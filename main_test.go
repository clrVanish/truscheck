package main

import (
	"net/http"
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