package web

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testMeJSON = `{"id":"6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60","username":"alice","city":"Москва","created_at":"2026-12-30T12:00:00Z"}`

type stubAPI struct {
	called     bool
	method     string
	path       string
	rawQuery   string
	body       string
	authHeader string
	remoteAddr string
	respond    func(w http.ResponseWriter, r *http.Request)
}

func (s *stubAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	s.called = true
	s.method = r.Method
	s.path = r.URL.Path
	s.rawQuery = r.URL.RawQuery
	s.body = string(body)
	s.authHeader = r.Header.Get("Authorization")
	s.remoteAddr = r.RemoteAddr

	if s.respond != nil {
		s.respond(w, r)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, testMeJSON)
}

func newTestWebApp(t *testing.T, api http.Handler, opts handlerOptions, logger *slog.Logger) *webApp {
	t.Helper()

	if opts.random == nil {
		opts.random = &countingReader{next: 1}
	}
	if opts.csrfKey == nil {
		opts.csrfKey = bytes.Repeat([]byte{0x42}, 32)
	}
	if opts.now == nil {
		opts.now = func() time.Time {
			return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		}
	}
	if logger == nil {
		logger = discardWebLogger()
	}

	return newWebApp(api, opts, logger)
}

func withSessionCookie(req *http.Request, token string) *http.Request {
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	return req
}

func TestRequirePageAuthWithoutCookieRedirectsToLogin(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/", "/history", "/stats"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			api := &stubAPI{}
			handler := newTestWebApp(t, api, handlerOptions{}, nil).routes()

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			if rec.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want 303", rec.Code)
			}
			if got := rec.Header().Get("Location"); got != "/login" {
				t.Errorf("Location = %q, want /login", got)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			if api.called {
				t.Error("API was called without session cookie")
			}
		})
	}
}

func TestRequirePageAuthSuccess(t *testing.T) {
	t.Parallel()

	api := &stubAPI{}
	app := newTestWebApp(t, api, handlerOptions{}, nil)

	const token = "session-token-value"
	const remoteAddr = "203.0.113.9:5555"

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/history", nil)
	req.RemoteAddr = remoteAddr
	withSessionCookie(req, token)

	app.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	if !api.called || api.method != http.MethodGet || api.path != apiMePath {
		t.Errorf("API request = %s %s (called=%v), want GET %s", api.method, api.path, api.called, apiMePath)
	}
	if api.authHeader != "Bearer "+token {
		t.Errorf("Authorization = %q, want Bearer %s", api.authHeader, token)
	}
	if api.remoteAddr != remoteAddr {
		t.Errorf("API RemoteAddr = %q, want %q", api.remoteAddr, remoteAddr)
	}

	var csrfCookie *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sessionCSRFCookieName {
			csrfCookie = cookie
		}
	}
	if csrfCookie == nil {
		t.Fatal("session CSRF cookie not set on protected page")
	}

	if strings.Contains(rec.Body.String(), token) {
		t.Error("page body leaks session token")
	}
}

func TestRequirePageAuthContextContainsUserAndCSRF(t *testing.T) {
	t.Parallel()

	api := &stubAPI{}
	app := newTestWebApp(t, api, handlerOptions{}, nil)

	var got pageData
	var gotOK bool
	probe := app.requirePageAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, gotOK = pageDataFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	rec := httptest.NewRecorder()
	req := withSessionCookie(httptest.NewRequest(http.MethodGet, "/history", nil), "session-token-value")
	probe.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !gotOK {
		t.Fatal("pageData is not present in request context")
	}
	if got.User == nil {
		t.Fatal("pageData.User is nil")
	}
	if got.User.ID != "6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60" {
		t.Errorf("User.ID = %q", got.User.ID)
	}
	if got.User.Username != "alice" {
		t.Errorf("User.Username = %q, want alice", got.User.Username)
	}
	if got.User.City != "Москва" {
		t.Errorf("User.City = %q, want Москва", got.User.City)
	}
	if got.CSRF == "" {
		t.Error("pageData.CSRF is empty")
	}
}

func TestRequirePageAuthUnauthorizedClearsCookiesAndRedirects(t *testing.T) {
	t.Parallel()

	api := &stubAPI{respond: func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
	}}
	handler := newTestWebApp(t, api, handlerOptions{}, nil).routes()

	rec := httptest.NewRecorder()
	req := withSessionCookie(httptest.NewRequest(http.MethodGet, "/", nil), "revoked-token")
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/login?expired=1" {
		t.Errorf("Location = %q, want /login?expired=1", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	cleared := map[string]bool{}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.MaxAge == -1 {
			cleared[cookie.Name] = true
		}
	}
	for _, name := range []string{sessionCookieName, sessionCSRFCookieName} {
		if !cleared[name] {
			t.Errorf("cookie %q was not cleared", name)
		}
	}
}

func TestRequirePageAuthServerErrorShowsErrorPageAndKeepsCookie(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		respond func(w http.ResponseWriter, r *http.Request)
	}{
		{
			name: "api 500",
			respond: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"error":"internal server error"}`)
			},
		},
		{
			name: "malformed json",
			respond: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"id":`)
			},
		},
		{
			name: "timeout",
			respond: func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
				w.WriteHeader(http.StatusGatewayTimeout)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var logs bytes.Buffer
			api := &stubAPI{respond: tc.respond}
			handler := newTestWebApp(t, api, handlerOptions{apiTimeout: 20 * time.Millisecond}, newWebTestLogger(&logs)).routes()

			const token = "secret-session-token"
			rec := httptest.NewRecorder()
			req := withSessionCookie(httptest.NewRequest(http.MethodGet, "/history", nil), token)
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", rec.Code)
			}
			if got := rec.Header().Get("Content-Type"); got != htmlContentType {
				t.Errorf("Content-Type = %q, want %q", got, htmlContentType)
			}

			body := rec.Body.String()
			for _, want := range []string{msgErrorHeading, msgLoadFailedMessage, msgRetryText, `href="/history"`} {
				if !strings.Contains(body, want) {
					t.Errorf("error page does not contain %q: %s", want, body)
				}
			}

			for _, cookie := range rec.Result().Cookies() {
				if cookie.Name == sessionCookieName && cookie.MaxAge == -1 {
					t.Error("session cookie was cleared on server error")
				}
			}

			if !strings.Contains(logs.String(), msgPageAuthFailed) {
				t.Errorf("missing auth failure log: %s", logs.String())
			}
			if strings.Contains(logs.String(), token) {
				t.Errorf("log leaks session token: %s", logs.String())
			}
		})
	}
}

func TestLoginPageExpiredMessage(t *testing.T) {
	t.Parallel()

	api := &stubAPI{}
	handler := newTestWebApp(t, api, handlerOptions{}, nil).routes()

	tests := []struct {
		name     string
		path     string
		wantText bool
	}{
		{name: "expired flag", path: "/login?expired=1", wantText: true},
		{name: "no flag", path: "/login", wantText: false},
		{name: "other query", path: "/login?other=1", wantText: false},
		{name: "register", path: "/register", wantText: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}

			body := rec.Body.String()
			if got := strings.Contains(body, msgSessionExpiredMessage); got != tc.wantText {
				t.Errorf("body contains expired message = %v, want %v: %s", got, tc.wantText, body)
			}
			if tc.wantText && !strings.Contains(body, `role="alert"`) {
				t.Errorf("expired message is not rendered as alert: %s", body)
			}
		})
	}
}
