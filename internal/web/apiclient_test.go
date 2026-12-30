package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"
)

type capturedWebAPIRequest struct {
	called      bool
	method      string
	path        string
	rawQuery    string
	body        string
	contentType string
	authHeader  string
	remoteAddr  string
	xffHeader   string
}

func TestAPICallerForwardsRequestAndReturnsResponse(t *testing.T) {
	t.Parallel()

	var captured capturedWebAPIRequest
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured = capturedWebAPIRequest{
			called:      true,
			method:      r.Method,
			path:        r.URL.Path,
			rawQuery:    r.URL.RawQuery,
			body:        string(body),
			contentType: r.Header.Get("Content-Type"),
			authHeader:  r.Header.Get("Authorization"),
			remoteAddr:  r.RemoteAddr,
			xffHeader:   r.Header.Get("X-Forwarded-For"),
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "42")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"ok":true}`)
	})

	caller := apiCaller{handler: handler, timeout: time.Second}

	resp, err := caller.do(context.Background(), webAPIRequest{
		method:      http.MethodPost,
		path:        apiLoginPath,
		body:        []byte(`{"username":"alice","password":"secret"}`),
		bearerToken: "token-value",
		remoteAddr:  "203.0.113.7:5555",
	})
	if err != nil {
		t.Fatalf("do() error = %v", err)
	}

	if !captured.called {
		t.Fatal("API handler was not called")
	}
	if captured.method != http.MethodPost {
		t.Errorf("method = %q, want POST", captured.method)
	}
	if captured.path != apiLoginPath {
		t.Errorf("path = %q, want %q", captured.path, apiLoginPath)
	}
	if captured.body != `{"username":"alice","password":"secret"}` {
		t.Errorf("body = %q", captured.body)
	}
	if captured.contentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", captured.contentType)
	}
	if captured.authHeader != "Bearer token-value" {
		t.Errorf("Authorization = %q, want Bearer token-value", captured.authHeader)
	}
	if captured.remoteAddr != "203.0.113.7:5555" {
		t.Errorf("RemoteAddr = %q, want original client address", captured.remoteAddr)
	}
	if captured.xffHeader != "" {
		t.Errorf("X-Forwarded-For = %q, want none", captured.xffHeader)
	}

	if resp.status != http.StatusCreated {
		t.Errorf("status = %d, want 201", resp.status)
	}
	if got := resp.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("response Content-Type = %q, want application/json", got)
	}
	if got := resp.header.Get("Retry-After"); got != "42" {
		t.Errorf("response Retry-After = %q, want 42", got)
	}
	if string(resp.body) != `{"ok":true}` {
		t.Errorf("response body = %q", resp.body)
	}
}

func TestAPICallerTimeout(t *testing.T) {
	t.Parallel()

	blocking := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		w.WriteHeader(http.StatusGatewayTimeout)
	})

	caller := apiCaller{handler: blocking, timeout: 20 * time.Millisecond}

	_, err := caller.do(context.Background(), webAPIRequest{
		method: http.MethodGet,
		path:   apiMePath,
	})

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("do() error = %v, want context.DeadlineExceeded", err)
	}
}
