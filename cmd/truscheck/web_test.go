package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRunServesWebPagesAndAPI(t *testing.T) {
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
	baseURL := "http://" + listener.Addr().String()

	var (
		loginResp *http.Response
		loginBody []byte
	)

	for i := 0; i < 50; i++ {
		select {
		case err := <-done:
			t.Fatalf("run() stopped unexpectedly: %v", err)
		default:
		}

		loginResp, err = client.Get(baseURL + "/login")
		if err == nil {
			loginBody, err = io.ReadAll(loginResp.Body)
			loginResp.Body.Close()
			if err != nil {
				t.Fatalf("read /login body: %v", err)
			}
			break
		}

		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("server did not start: %v", err)
	}

	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /login status = %d, want 200", loginResp.StatusCode)
	}
	if got := loginResp.Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("GET /login Content-Type = %q, want text/html; charset=utf-8", got)
	}
	if got := loginResp.Header.Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
		t.Errorf("GET /login Content-Security-Policy = %q, want strict CSP", got)
	}
	if got := loginResp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("GET /login X-Content-Type-Options = %q, want nosniff", got)
	}
	if !strings.Contains(string(loginBody), `<html lang="ru">`) {
		t.Errorf("GET /login body is not the Russian HTML page: %s", loginBody)
	}

	healthResp, err := client.Get(baseURL + "/health")
	if err != nil {
		t.Fatalf("GET /health: %v", err)
	}
	healthBody, err := io.ReadAll(healthResp.Body)
	healthResp.Body.Close()
	if err != nil {
		t.Fatalf("read /health body: %v", err)
	}
	if healthResp.StatusCode != http.StatusOK {
		t.Errorf("GET /health status = %d, want 200", healthResp.StatusCode)
	}
	if string(healthBody) != "ok" {
		t.Errorf("GET /health body = %q, want ok", healthBody)
	}
	if got := healthResp.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("GET /health Content-Type = %q, want text/plain; charset=utf-8", got)
	}
	if got := healthResp.Header.Get("Content-Security-Policy"); got != "" {
		t.Errorf("GET /health should not have web CSP header, got %q", got)
	}

	meResp, err := client.Get(baseURL + "/api/v1/me")
	if err != nil {
		t.Fatalf("GET /api/v1/me: %v", err)
	}
	meBody, err := io.ReadAll(meResp.Body)
	meResp.Body.Close()
	if err != nil {
		t.Fatalf("read /api/v1/me body: %v", err)
	}
	if meResp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/me status = %d, want 401", meResp.StatusCode)
	}
	if got := strings.TrimSpace(string(meBody)); got != `{"error":"unauthorized"}` {
		t.Errorf("GET /api/v1/me body = %q, want unauthorized JSON", got)
	}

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
