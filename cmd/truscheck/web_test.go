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

	if got := loginResp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET /login Cache-Control = %q, want no-store", got)
	}
	loginCookies := loginResp.Header.Values("Set-Cookie")
	if len(loginCookies) == 0 {
		t.Fatal("GET /login did not set a pre-login CSRF cookie")
	}
	foundSecureCSRF := false
	for _, setCookie := range loginCookies {
		if strings.HasPrefix(setCookie, "__Host-truscheck_csrf=") && strings.Contains(setCookie, "; Secure") && strings.Contains(setCookie, "HttpOnly") {
			foundSecureCSRF = true
		}
	}
	if !foundSecureCSRF {
		t.Errorf("GET /login Set-Cookie = %q, want __Host-truscheck_csrf with Secure", loginCookies)
	}

	noRedirectClient := &http.Client{
		Timeout: time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	homeResp, err := noRedirectClient.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_, _ = io.Copy(io.Discard, homeResp.Body)
	homeResp.Body.Close()
	if homeResp.StatusCode != http.StatusSeeOther {
		t.Errorf("GET / without session status = %d, want 303", homeResp.StatusCode)
	}
	if got := homeResp.Header.Get("Location"); got != "/login" {
		t.Errorf("GET / without session Location = %q, want /login", got)
	}
	if got := homeResp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET / without session Cache-Control = %q, want no-store", got)
	}

	logoutResp, err := noRedirectClient.Get(baseURL + "/logout")
	if err != nil {
		t.Fatalf("GET /logout: %v", err)
	}
	_, _ = io.Copy(io.Discard, logoutResp.Body)
	logoutResp.Body.Close()
	if logoutResp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /logout status = %d, want 405", logoutResp.StatusCode)
	}
	if got := logoutResp.Header.Get("Allow"); !strings.Contains(got, http.MethodPost) {
		t.Errorf("GET /logout Allow = %q, want POST", got)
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
