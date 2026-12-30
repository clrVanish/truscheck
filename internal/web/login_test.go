package web

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func loginFormRequest(csrfToken string, cookie *http.Cookie, username, password string) *http.Request {
	form := url.Values{
		"username":    {username},
		"password":    {password},
		csrfFormField: {csrfToken},
	}
	req := httptest.NewRequest(http.MethodPost, loginPath, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "203.0.113.30:5555"

	if cookie != nil {
		req.AddCookie(cookie)
	}

	return req
}

func preLoginCSRFCookieFrom(t *testing.T, handler http.Handler) (*http.Cookie, string) {
	t.Helper()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, loginPath, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /login status = %d, want 200", rec.Code)
	}

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == preLoginCSRFCookieName || cookie.Name == securePreLoginCSRFCookieName {
			token, _, ok := strings.Cut(cookie.Value, csrfCookieSeparator)
			if !ok || token == "" {
				t.Fatalf("malformed pre-login csrf cookie %q", cookie.Value)
			}
			return cookie, token
		}
	}

	t.Fatal("pre-login CSRF cookie was not issued")

	return nil, ""
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}

	return nil
}

func TestAuthPagesIssueCSRFCookie(t *testing.T) {
	t.Parallel()

	for _, path := range []string{loginPath, registerPath} {
		for _, secure := range []bool{false, true} {
			t.Run(path+"/secure="+map[bool]string{false: "false", true: "true"}[secure], func(t *testing.T) {
				t.Parallel()

				api := &stubAPI{}
				handler := newTestWebApp(t, api, handlerOptions{cookieSecure: secure}, nil).routes()

				first := httptest.NewRecorder()
				handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, path, nil))

				if first.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", first.Code)
				}
				if got := first.Header().Get("Cache-Control"); got != "no-store" {
					t.Errorf("Cache-Control = %q, want no-store", got)
				}

				wantName := preLoginCSRFCookieName
				if secure {
					wantName = securePreLoginCSRFCookieName
				}

				cookie := findCookie(first.Result().Cookies(), wantName)
				if cookie == nil {
					t.Fatalf("cookie %q not set: %q", wantName, first.Header().Values("Set-Cookie"))
				}
				if !cookie.HttpOnly || cookie.Secure != secure || cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode {
					t.Errorf("csrf cookie attributes wrong: %+v", cookie)
				}
				if cookie.MaxAge != 0 {
					t.Errorf("csrf cookie MaxAge = %d, want 0 (no Max-Age)", cookie.MaxAge)
				}

				reuseReq := httptest.NewRequest(http.MethodGet, path, nil)
				reuseReq.AddCookie(cookie)
				reuse := httptest.NewRecorder()
				handler.ServeHTTP(reuse, reuseReq)

				if reuse.Code != http.StatusOK {
					t.Fatalf("second status = %d, want 200", reuse.Code)
				}
				if len(reuse.Result().Cookies()) != 0 {
					t.Errorf("valid csrf cookie was not reused: %q", reuse.Header().Values("Set-Cookie"))
				}
			})
		}
	}
}

func TestAuthPagesPassCSRFToTemplates(t *testing.T) {
	t.Parallel()

	api := &stubAPI{}
	app := newTestWebApp(t, api, handlerOptions{}, nil)

	templateContent := `{{define "title"}}t{{end}}{{define "content"}}{{.CSRF}}|{{.LoginNote}}{{end}}`
	fsys := testPageFS("")
	fsys["templates/pages/login.html"] = &fstest.MapFile{Data: []byte(templateContent)}
	fsys["templates/pages/register.html"] = &fstest.MapFile{Data: []byte(templateContent)}

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}
	renderer, err := newPageRenderer(fsys, manifest, discardWebLogger())
	if err != nil {
		t.Fatalf("newPageRenderer() error = %v", err)
	}
	app.renderer = renderer

	rec := httptest.NewRecorder()
	app.loginPage().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login?expired=1", nil))

	cookie := findCookie(rec.Result().Cookies(), preLoginCSRFCookieName)
	if cookie == nil {
		t.Fatal("pre-login csrf cookie not set")
	}
	token, _, _ := strings.Cut(cookie.Value, csrfCookieSeparator)

	if got := rec.Body.String(); got != "t|"+token+"|"+msgSessionExpiredMessage {
		t.Errorf("rendered data = %q, want token and expired message", got)
	}

	regRec := httptest.NewRecorder()
	app.registerPage().ServeHTTP(regRec, httptest.NewRequest(http.MethodGet, "/register", nil))

	regCookie := findCookie(regRec.Result().Cookies(), preLoginCSRFCookieName)
	if regCookie == nil {
		t.Fatal("register pre-login csrf cookie not set")
	}
	regToken, _, _ := strings.Cut(regCookie.Value, csrfCookieSeparator)
	if got := regRec.Body.String(); got != "t|"+regToken+"|" {
		t.Errorf("register rendered data = %q, want token without note", got)
	}
}

func TestLoginSuccess(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	api := &stubAPI{respond: func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"access_token":"access-token-123","expires_at":"2026-12-31T12:00:00Z"}`)
	}}
	app := newTestWebApp(t, api, handlerOptions{}, newWebTestLogger(&logs))
	handler := app.routes()

	csrfCookie, csrfToken := preLoginCSRFCookieFrom(t, handler)
	req := loginFormRequest(csrfToken, csrfCookie, "alice", "secret-pass")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/" {
		t.Errorf("Location = %q, want /", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q, want empty", rec.Body.String())
	}

	sessionCookie := findCookie(rec.Result().Cookies(), sessionCookieName)
	if sessionCookie == nil {
		t.Fatal("session cookie not set")
	}
	if sessionCookie.Value != "access-token-123" {
		t.Errorf("session cookie value = %q", sessionCookie.Value)
	}
	if !sessionCookie.HttpOnly || sessionCookie.Secure || sessionCookie.Path != "/" || sessionCookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("session cookie attributes wrong: %+v", sessionCookie)
	}
	if sessionCookie.Domain != "" {
		t.Errorf("session cookie Domain = %q, want empty", sessionCookie.Domain)
	}
	if sessionCookie.MaxAge != 86400 {
		t.Errorf("session cookie MaxAge = %d, want 86400", sessionCookie.MaxAge)
	}

	sessionCSRF := findCookie(rec.Result().Cookies(), sessionCSRFCookieName)
	if sessionCSRF == nil {
		t.Fatal("session CSRF cookie not set")
	}
	if _, ok := app.csrf.parseCookieValue(csrfKindSession, sessionCSRF.Value, "access-token-123"); !ok {
		t.Errorf("session CSRF cookie is not bound to the access token: %q", sessionCSRF.Value)
	}

	if !api.called || api.method != http.MethodPost || api.path != apiLoginPath {
		t.Errorf("API call = %s %s (called=%v), want POST %s", api.method, api.path, api.called, apiLoginPath)
	}
	if api.body != `{"username":"alice","password":"secret-pass"}` {
		t.Errorf("API body = %q", api.body)
	}
	if api.authHeader != "" {
		t.Errorf("Authorization = %q, want empty for login", api.authHeader)
	}
	if api.remoteAddr != "203.0.113.30:5555" {
		t.Errorf("API RemoteAddr = %q, want original client address", api.remoteAddr)
	}

	responseBody := rec.Body.String()
	for _, secret := range []string{"access-token-123", "secret-pass", csrfToken} {
		if strings.Contains(responseBody, secret) {
			t.Errorf("response body leaks %q", secret)
		}
		if strings.Contains(logs.String(), secret) {
			t.Errorf("logs leak %q: %s", secret, logs.String())
		}
	}
}

func TestLoginCookieSecureAndMaxAge(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		secure     bool
		expiresAt  time.Time
		wantName   string
		wantMaxAge int
	}{
		{
			name:       "secure cookie host prefix",
			secure:     true,
			expiresAt:  now.Add(24 * time.Hour),
			wantName:   secureSessionCookieName,
			wantMaxAge: 86400,
		},
		{
			name:       "sub-second positive lifetime is max-age 1",
			secure:     false,
			expiresAt:  now.Add(500 * time.Millisecond),
			wantName:   sessionCookieName,
			wantMaxAge: 1,
		},
		{
			name:       "capped at 24h",
			secure:     false,
			expiresAt:  now.Add(25 * time.Hour),
			wantName:   sessionCookieName,
			wantMaxAge: 86400,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			expires := tc.expiresAt.UTC().Format(time.RFC3339Nano)
			api := &stubAPI{respond: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"access_token":"token-value","expires_at":"`+expires+`"}`)
			}}
			app := newTestWebApp(t, api, handlerOptions{
				cookieSecure: tc.secure,
				now:          func() time.Time { return now },
			}, nil)
			handler := app.routes()

			csrfCookie, csrfToken := preLoginCSRFCookieFrom(t, handler)
			req := loginFormRequest(csrfToken, csrfCookie, "alice", "secret-pass")

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want 303", rec.Code)
			}

			cookie := findCookie(rec.Result().Cookies(), tc.wantName)
			if cookie == nil {
				t.Fatalf("cookie %q not set: %q", tc.wantName, rec.Header().Values("Set-Cookie"))
			}
			if cookie.Secure != tc.secure {
				t.Errorf("Secure = %v, want %v", cookie.Secure, tc.secure)
			}
			if cookie.MaxAge != tc.wantMaxAge {
				t.Errorf("MaxAge = %d, want %d", cookie.MaxAge, tc.wantMaxAge)
			}
		})
	}
}

func TestLoginRequiresCSRF(t *testing.T) {
	t.Parallel()

	api := &stubAPI{}
	handler := newTestWebApp(t, api, handlerOptions{}, nil).routes()

	csrfCookie, _ := preLoginCSRFCookieFrom(t, handler)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, loginFormRequest("", csrfCookie, "alice", "secret-pass"))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if api.called {
		t.Error("API was called without valid CSRF")
	}
	if strings.Contains(rec.Body.String(), "secret-pass") {
		t.Error("403 page leaks password")
	}
}

func TestLoginFailureResponses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		respond       func(w http.ResponseWriter, r *http.Request)
		wantStatus    int
		wantRetry     string
		wantHeader    map[string]string
		wantErrorPage bool
		wantLogMsg    bool
	}{
		{
			name: "401 invalid credentials",
			respond: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":"invalid credentials"}`)
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "429 rate limited with retry-after",
			respond: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "42")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":"too many requests"}`)
			},
			wantStatus: http.StatusTooManyRequests,
			wantHeader: map[string]string{"Retry-After": "42"},
		},
		{
			name: "500 server error",
			respond: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"error":"internal server error"}`)
			},
			wantStatus:    http.StatusInternalServerError,
			wantRetry:     `href="/login"`,
			wantErrorPage: true,
			wantLogMsg:    true,
		},
		{
			name: "invalid json",
			respond: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{bad`)
			},
			wantStatus:    http.StatusInternalServerError,
			wantRetry:     `href="/login"`,
			wantErrorPage: true,
			wantLogMsg:    true,
		},
		{
			name: "expires_at in the past",
			respond: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"access_token":"token-value","expires_at":"2026-12-30T11:59:59Z"}`)
			},
			wantStatus:    http.StatusInternalServerError,
			wantRetry:     `href="/login"`,
			wantErrorPage: true,
			wantLogMsg:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var logs bytes.Buffer
			api := &stubAPI{respond: tc.respond}
			app := newTestWebApp(t, api, handlerOptions{apiTimeout: 20 * time.Millisecond}, newWebTestLogger(&logs))
			handler := app.routes()

			csrfCookie, csrfToken := preLoginCSRFCookieFrom(t, handler)
			req := loginFormRequest(csrfToken, csrfCookie, "alice", "secret-pass")

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			for name, want := range tc.wantHeader {
				if got := rec.Header().Get(name); got != want {
					t.Errorf("header %s = %q, want %q", name, got, want)
				}
			}

			body := rec.Body.String()
			if !strings.Contains(body, msgLoginFailedMessage) {
				t.Errorf("body does not contain login failure message: %s", body)
			}
			if tc.wantErrorPage {
				if !strings.Contains(body, msgErrorHeading) || !strings.Contains(body, msgRetryText) {
					t.Errorf("expected error page with retry link: %s", body)
				}
				if !strings.Contains(body, tc.wantRetry) {
					t.Errorf("error page does not contain retry link %q: %s", tc.wantRetry, body)
				}
			}

			if findCookie(rec.Result().Cookies(), sessionCookieName) != nil {
				t.Error("session cookie must not be set on login failure")
			}

			if tc.wantLogMsg {
				if !strings.Contains(logs.String(), msgLoginFailed) {
					t.Errorf("missing login failure log: %s", logs.String())
				}
			} else if strings.Contains(logs.String(), msgLoginFailed) {
				t.Errorf("unexpected login failure log for %s: %s", tc.name, logs.String())
			}

			for _, secret := range []string{"secret-pass", "token-value", csrfToken} {
				if strings.Contains(body, secret) {
					t.Errorf("response body leaks %q", secret)
				}
				if strings.Contains(logs.String(), secret) {
					t.Errorf("logs leak %q: %s", secret, logs.String())
				}
			}
		})
	}
}
