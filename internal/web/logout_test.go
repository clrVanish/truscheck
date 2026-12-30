package web

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func sessionCSRFCookieFor(t *testing.T, app *webApp, accessToken string) *http.Cookie {
	t.Helper()

	rec := httptest.NewRecorder()
	app.csrf.sessionToken(rec, httptest.NewRequest(http.MethodGet, "/", nil), accessToken)

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sessionCSRFCookieName {
			return cookie
		}
	}

	t.Fatal("session CSRF cookie was not issued")

	return nil
}

func logoutRequest(csrfToken, sessionToken string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, logoutPath, strings.NewReader(url.Values{csrfFormField: {csrfToken}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "203.0.113.20:4444"
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sessionToken})
	req.AddCookie(&http.Cookie{Name: sessionCSRFCookieName, Value: "placeholder"})

	return req
}

func newLogoutRequest(t *testing.T, app *webApp, csrfCookie *http.Cookie, token string) *http.Request {
	t.Helper()

	req := logoutRequest(token, "session-token")
	req.Header.Set("Cookie", "")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "session-token"})
	req.AddCookie(csrfCookie)

	return req
}

func TestLogoutSuccess(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusNoContent, http.StatusUnauthorized} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()

			var logs bytes.Buffer
			api := &stubAPI{respond: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}}
			app := newTestWebApp(t, api, handlerOptions{}, newWebTestLogger(&logs))
			handler := app.routes()

			csrfCookie := sessionCSRFCookieFor(t, app, "session-token")
			csrfToken, _, _ := strings.Cut(csrfCookie.Value, csrfCookieSeparator)
			req := newLogoutRequest(t, app, csrfCookie, csrfToken)

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want 303", rec.Code)
			}
			if got := rec.Header().Get("Location"); got != loginPath {
				t.Errorf("Location = %q, want /login", got)
			}
			if got := rec.Header().Get("Clear-Site-Data"); got != `"cache", "cookies", "storage"` {
				t.Errorf("Clear-Site-Data = %q", got)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			if rec.Body.Len() != 0 {
				t.Errorf("body = %q, want empty", rec.Body.String())
			}

			if !api.called || api.method != http.MethodPost || api.path != apiLogoutPath {
				t.Errorf("API call = %s %s (called=%v), want POST %s", api.method, api.path, api.called, apiLogoutPath)
			}
			if api.authHeader != "Bearer session-token" {
				t.Errorf("Authorization = %q, want Bearer session-token", api.authHeader)
			}
			if api.remoteAddr != "203.0.113.20:4444" {
				t.Errorf("RemoteAddr = %q, want original client address", api.remoteAddr)
			}
			if api.body != "" {
				t.Errorf("API body = %q, want empty", api.body)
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

			if strings.Contains(logs.String(), "session-token") || strings.Contains(logs.String(), csrfToken) {
				t.Errorf("logs leak token: %s", logs.String())
			}
		})
	}
}

func TestLogoutServerError(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	api := &stubAPI{respond: func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}}
	app := newTestWebApp(t, api, handlerOptions{}, newWebTestLogger(&logs))
	handler := app.routes()

	csrfCookie := sessionCSRFCookieFor(t, app, "session-token")
	csrfToken, _, _ := strings.Cut(csrfCookie.Value, csrfCookieSeparator)
	req := newLogoutRequest(t, app, csrfCookie, csrfToken)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != htmlContentType {
		t.Errorf("Content-Type = %q, want %q", got, htmlContentType)
	}

	body := rec.Body.String()
	for _, want := range []string{msgErrorHeading, msgLogoutFailedMessage} {
		if !strings.Contains(body, want) {
			t.Errorf("error page does not contain %q: %s", want, body)
		}
	}
	if strings.Contains(body, msgRetryText) {
		t.Errorf("logout 500 page must not contain retry link: %s", body)
	}
	if got := rec.Header().Get("Clear-Site-Data"); got != "" {
		t.Errorf("Clear-Site-Data = %q, want empty on error", got)
	}
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sessionCookieName && cookie.MaxAge == -1 {
			t.Error("session cookie was cleared on logout error")
		}
		if cookie.Name == sessionCSRFCookieName && cookie.MaxAge == -1 {
			t.Error("session CSRF cookie was cleared on logout error")
		}
	}

	if !strings.Contains(logs.String(), msgLogoutFailed) {
		t.Errorf("missing logout failure log: %s", logs.String())
	}
	if strings.Contains(logs.String(), "session-token") {
		t.Errorf("log leaks session token: %s", logs.String())
	}
}

func TestLogoutRequiresCSRF(t *testing.T) {
	t.Parallel()

	api := &stubAPI{respond: func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}}
	app := newTestWebApp(t, api, handlerOptions{}, nil)
	handler := app.routes()

	csrfCookie := sessionCSRFCookieFor(t, app, "session-token")

	req := httptest.NewRequest(http.MethodPost, logoutPath, strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "session-token"})
	req.AddCookie(csrfCookie)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if api.called {
		t.Error("API was called without valid CSRF")
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if !strings.Contains(rec.Body.String(), msgCSRFHeading) {
		t.Errorf("body is not the CSRF error page: %s", rec.Body.String())
	}
}

func TestLogoutOtherMethodsReturn405(t *testing.T) {
	t.Parallel()

	api := &stubAPI{respond: func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "{}")
	}}
	handler := newTestWebApp(t, api, handlerOptions{}, nil).routes()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, logoutPath, nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); !strings.Contains(got, http.MethodPost) {
		t.Errorf("Allow = %q, want POST", got)
	}
	if api.called {
		t.Error("API was called for non-POST /logout")
	}
}
