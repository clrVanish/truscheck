package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"truscheck/internal/api"
	"truscheck/internal/config"
	"truscheck/internal/db/dbtest"
)

func TestWebSessionIntegration(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	ctx := dbtest.Context(t)
	_, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	apiHandler := api.NewHandler(pool, config.DefaultCheckInCooldown, discardWebLogger())
	handler := NewHandler(apiHandler, false, discardWebLogger())

	const (
		username   = "alice_it"
		password   = "correct horse battery"
		flowAddr   = "198.51.100.10:4000"
		limitAddr1 = "203.0.113.1:4000"
		limitAddr2 = "203.0.113.2:4000"
	)

	// Register a user through the delegated JSON API.
	registerBody, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		t.Fatalf("marshal register body: %v", err)
	}
	registerReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(string(registerBody)))
	registerReq.Header.Set("Content-Type", "application/json")
	registerReq.RemoteAddr = flowAddr
	registerRec := httptest.NewRecorder()
	handler.ServeHTTP(registerRec, registerReq)
	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register status = %d, want 201 (body: %s)", registerRec.Code, registerRec.Body.String())
	}

	// GET /login issues the pre-login CSRF cookie.
	preCSRFCookie, preCSRFToken := preLoginCSRFCookieFrom(t, handler)

	// POST /login creates the session and sets the HttpOnly cookie.
	loginReq := loginFormRequest(preCSRFToken, preCSRFCookie, username, password)
	loginReq.RemoteAddr = flowAddr
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusSeeOther {
		t.Fatalf("login status = %d, want 303 (body: %s)", loginRec.Code, loginRec.Body.String())
	}
	if got := loginRec.Header().Get("Location"); got != "/" {
		t.Fatalf("login Location = %q, want /", got)
	}
	if got := loginRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("login Cache-Control = %q, want no-store", got)
	}

	sessionCookie := findCookie(loginRec.Result().Cookies(), sessionCookieName)
	if sessionCookie == nil {
		t.Fatalf("session cookie not set: %q", loginRec.Header().Values("Set-Cookie"))
	}
	if !sessionCookie.HttpOnly || sessionCookie.Secure || sessionCookie.Path != "/" || sessionCookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("session cookie attributes wrong: %+v", sessionCookie)
	}
	if sessionCookie.MaxAge <= 0 || sessionCookie.MaxAge > 86400 {
		t.Errorf("session cookie MaxAge = %d, want 1..86400", sessionCookie.MaxAge)
	}
	sessionCSRFCookie := findCookie(loginRec.Result().Cookies(), sessionCSRFCookieName)
	if sessionCSRFCookie == nil {
		t.Fatalf("session CSRF cookie not set: %q", loginRec.Header().Values("Set-Cookie"))
	}
	sessionCSRFToken, _, ok := strings.Cut(sessionCSRFCookie.Value, csrfCookieSeparator)
	if !ok || sessionCSRFToken == "" {
		t.Fatalf("malformed session CSRF cookie %q", sessionCSRFCookie.Value)
	}

	oldToken := sessionCookie.Value

	// Protected page is available with the session cookie.
	homeReq := httptest.NewRequest(http.MethodGet, "/", nil)
	homeReq.AddCookie(sessionCookie)
	homeReq.AddCookie(sessionCSRFCookie)
	homeRec := httptest.NewRecorder()
	handler.ServeHTTP(homeRec, homeReq)
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET / with session status = %d, want 200", homeRec.Code)
	}
	if got := homeRec.Header().Get("Content-Type"); got != htmlContentType {
		t.Errorf("GET / Content-Type = %q, want %q", got, htmlContentType)
	}
	if strings.Contains(homeRec.Body.String(), oldToken) {
		t.Error("protected page body leaks session token")
	}

	// POST /logout revokes the session, clears cookies and redirects.
	logoutForm := url.Values{csrfFormField: {sessionCSRFToken}}.Encode()
	logoutReq := httptest.NewRequest(http.MethodPost, logoutPath, strings.NewReader(logoutForm))
	logoutReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	logoutReq.RemoteAddr = flowAddr
	logoutReq.AddCookie(sessionCookie)
	logoutReq.AddCookie(sessionCSRFCookie)
	logoutRec := httptest.NewRecorder()
	handler.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusSeeOther {
		t.Fatalf("logout status = %d, want 303 (body: %s)", logoutRec.Code, logoutRec.Body.String())
	}
	if got := logoutRec.Header().Get("Location"); got != loginPath {
		t.Errorf("logout Location = %q, want /login", got)
	}
	if got := logoutRec.Header().Get("Clear-Site-Data"); got != `"cache", "cookies", "storage"` {
		t.Errorf("logout Clear-Site-Data = %q", got)
	}
	cleared := map[string]bool{}
	for _, cookie := range logoutRec.Result().Cookies() {
		if cookie.MaxAge == -1 {
			cleared[cookie.Name] = true
		}
	}
	for _, name := range []string{sessionCookieName, sessionCSRFCookieName} {
		if !cleared[name] {
			t.Errorf("logout did not clear cookie %q", name)
		}
	}

	// The old token is revoked in the API.
	meReq := httptest.NewRequest(http.MethodGet, apiMePath, nil)
	meReq.Header.Set("Authorization", "Bearer "+oldToken)
	meRec := httptest.NewRecorder()
	handler.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/me with revoked token status = %d, want 401", meRec.Code)
	}

	// The old cookie no longer grants access and the login page shows the expiry message.
	oldHomeReq := httptest.NewRequest(http.MethodGet, "/", nil)
	oldHomeReq.AddCookie(sessionCookie)
	oldHomeRec := httptest.NewRecorder()
	handler.ServeHTTP(oldHomeRec, oldHomeReq)
	if oldHomeRec.Code != http.StatusSeeOther {
		t.Fatalf("GET / with old cookie status = %d, want 303", oldHomeRec.Code)
	}
	if got := oldHomeRec.Header().Get("Location"); got != "/login?expired=1" {
		t.Errorf("GET / with old cookie Location = %q, want /login?expired=1", got)
	}
	if findCookie(oldHomeRec.Result().Cookies(), sessionCookieName) == nil {
		t.Error("GET / with old cookie did not clear the session cookie")
	}

	expiredRec := httptest.NewRecorder()
	handler.ServeHTTP(expiredRec, httptest.NewRequest(http.MethodGet, "/login?expired=1", nil))
	if expiredRec.Code != http.StatusOK {
		t.Errorf("GET /login?expired=1 status = %d, want 200", expiredRec.Code)
	}
	if !strings.Contains(expiredRec.Body.String(), msgSessionExpiredMessage) {
		t.Error("GET /login?expired=1 does not show the expiry message")
	}

	// GET /logout is 405.
	logoutGetRec := httptest.NewRecorder()
	handler.ServeHTTP(logoutGetRec, httptest.NewRequest(http.MethodGet, "/logout", nil))
	if logoutGetRec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /logout status = %d, want 405", logoutGetRec.Code)
	}
	if got := logoutGetRec.Header().Get("Allow"); !strings.Contains(got, http.MethodPost) {
		t.Errorf("GET /logout Allow = %q, want POST", got)
	}

	// The login rate limit still counts per client IP through the web layer.
	limitCSRFCookie, limitCSRFToken := preLoginCSRFCookieFrom(t, handler)
	for attempt := 1; attempt <= 10; attempt++ {
		req := loginFormRequest(limitCSRFToken, limitCSRFCookie, username, "wrong-password")
		req.RemoteAddr = limitAddr1
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("attempt %d from %s was rate limited too early (status 429)", attempt, limitAddr1)
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d from %s status = %d, want 401", attempt, limitAddr1, rec.Code)
		}
	}

	eleventh := loginFormRequest(limitCSRFToken, limitCSRFCookie, username, "wrong-password")
	eleventh.RemoteAddr = limitAddr1
	eleventhRec := httptest.NewRecorder()
	handler.ServeHTTP(eleventhRec, eleventh)
	if eleventhRec.Code != http.StatusTooManyRequests {
		t.Errorf("11th attempt from %s status = %d, want 429", limitAddr1, eleventhRec.Code)
	}

	otherIP := loginFormRequest(limitCSRFToken, limitCSRFCookie, username, "wrong-password")
	otherIP.RemoteAddr = limitAddr2
	otherIPRec := httptest.NewRecorder()
	handler.ServeHTTP(otherIPRec, otherIP)
	if otherIPRec.Code != http.StatusUnauthorized {
		t.Errorf("attempt from %s status = %d, want 401 (per-IP limit)", limitAddr2, otherIPRec.Code)
	}
}
