package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const (
	pageHTMLContentType  = "text/html; charset=utf-8"
	viewportMeta         = `<meta name="viewport" content="width=device-width, initial-scale=1">`
	baseTitlePlaceholder = "<title>"
	scriptOpenTag        = "<script"
	styleOpenTag         = "<style"
	inlineStyleAttr      = "style="
	skipLinkMarkup       = `<a class="skip-link" href="#main">Перейти к содержимому</a>`
	mainLandmarkMarkup   = `<main id="main" class="page" tabindex="-1">`
	pageTestUnknownPath  = "/unknown"
	pageTestUnknownQuery = "x=1"
	expectedCSP          = "default-src 'self'; style-src 'self'; script-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
)

type capturedAPIRequest struct {
	mu         sync.Mutex
	called     bool
	method     string
	path       string
	rawQuery   string
	body       string
	header     http.Header
	remoteAddr string
}

func newStubAPIHandler(captured *capturedAPIRequest) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured.mu.Lock()
		captured.called = true
		captured.method = r.Method
		captured.path = r.URL.Path
		captured.rawQuery = r.URL.RawQuery
		captured.body = string(body)
		captured.header = r.Header.Clone()
		captured.remoteAddr = r.RemoteAddr
		captured.mu.Unlock()

		if r.Method == http.MethodGet && r.URL.Path == apiMePath {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, testMeJSON)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-API-Handler", "true")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"api":"ok"}`)
	})
}

func webRequestWithSession(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "test-session-token"})

	return req
}

func isProtectedPage(path string) bool {
	return path == "/" || path == "/history" || path == "/stats"
}

func TestPageRoutes(t *testing.T) {
	t.Parallel()

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	tests := []struct {
		name     string
		path     string
		title    string
		heading  string
		wantHome bool
	}{
		{name: "home", path: "/", title: "<title>Truscheck</title>", heading: "Truscheck", wantHome: true},
		{name: "login", path: "/login", title: "<title>Вход — Truscheck</title>", heading: "Вход"},
		{name: "register", path: "/register", title: "<title>Регистрация — Truscheck</title>", heading: "Регистрация"},
		{name: "history", path: "/history", title: "<title>История — Truscheck</title>", heading: "История"},
		{name: "stats", path: "/stats", title: "<title>Статистика — Truscheck</title>", heading: "Статистика"},
	}

	handler := NewHandler(newStubAPIHandler(&capturedAPIRequest{}), false, discardWebLogger())

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var req *http.Request
			if isProtectedPage(tc.path) {
				req = webRequestWithSession(http.MethodGet, tc.path, nil)
			} else {
				req = httptest.NewRequest(http.MethodGet, tc.path, nil)
			}

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Header().Get("Content-Type"); got != pageHTMLContentType {
				t.Errorf("Content-Type = %q, want %q", got, pageHTMLContentType)
			}

			body := rec.Body.String()

			for _, want := range []string{
				"<!doctype html>",
				`<html lang="ru">`,
				viewportMeta,
				tc.title,
				skipLinkMarkup,
				mainLandmarkMarkup,
				"<h1>" + tc.heading + "</h1>",
				`href="/assets/` + manifest.version + `/css/app.css"`,
				`href="/assets/` + manifest.version + `/favicon.svg"`,
				`rel="icon" type="image/svg+xml"`,
				`rel="preload" href="/assets/` + manifest.version + `/fonts/Montserrat-cyrillic.woff2" as="font" type="font/woff2" crossorigin`,
				`rel="preload" href="/assets/` + manifest.version + `/fonts/Inter-cyrillic.woff2" as="font" type="font/woff2" crossorigin`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("page %s does not contain %q", tc.path, want)
				}
			}

			if got := strings.Count(body, "<h1"); got != 1 {
				t.Errorf("page %s has %d h1 elements, want 1", tc.path, got)
			}
			if got := strings.Count(body, baseTitlePlaceholder); got != 1 {
				t.Errorf("page %s has %d title elements, want 1", tc.path, got)
			}

			for _, forbidden := range []string{scriptOpenTag, styleOpenTag, inlineStyleAttr} {
				if strings.Contains(body, forbidden) {
					t.Errorf("page %s contains forbidden inline markup %q", tc.path, forbidden)
				}
			}

			if tc.wantHome {
				if !strings.Contains(body, `<svg class="illustration-underwear"`) {
					t.Error("home page does not contain inline underwear illustration")
				}
				if !strings.Contains(body, `aria-hidden="true"`) || !strings.Contains(body, `focusable="false"`) {
					t.Error("home illustration is not hidden from assistive technology")
				}
			}

			for _, assetPath := range []string{
				"css/app.css",
				"favicon.svg",
				"fonts/Montserrat-cyrillic.woff2",
				"fonts/Inter-cyrillic.woff2",
			} {
				assetRec := httptest.NewRecorder()
				handler.ServeHTTP(assetRec, httptest.NewRequest(http.MethodGet, "/assets/"+manifest.version+"/"+assetPath, nil))
				if assetRec.Code != http.StatusOK {
					t.Errorf("asset %s referenced by %s returned %d, want 200", assetPath, tc.path, assetRec.Code)
				}
			}
		})
	}
}

func TestPageNotFound(t *testing.T) {
	t.Parallel()

	captured := &capturedAPIRequest{}
	handler := NewHandler(newStubAPIHandler(captured), false, discardWebLogger())

	req := httptest.NewRequest(http.MethodGet, pageTestUnknownPath+"?"+pageTestUnknownQuery, nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != pageHTMLContentType {
		t.Errorf("Content-Type = %q, want %q", got, pageHTMLContentType)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != expectedCSP {
		t.Errorf("Content-Security-Policy = %q, want %q", got, expectedCSP)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("Referrer-Policy = %q, want same-origin", got)
	}
	if captured.called {
		t.Error("API handler was called for the 404 page")
	}

	body := rec.Body.String()
	for _, want := range []string{
		"<!doctype html>",
		`<html lang="ru">`,
		viewportMeta,
		"<title>Страница не найдена — Truscheck</title>",
		skipLinkMarkup,
		mainLandmarkMarkup,
		`<div class="auth-card">`,
		"<h1>Страница не найдена</h1>",
		`<a class="link" href="/">На главную</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("404 page does not contain %q: %s", want, body)
		}
	}
	if strings.Contains(body, "<header") {
		t.Errorf("404 page must not render the app header: %s", body)
	}
	if got := strings.Count(body, "<h1"); got != 1 {
		t.Errorf("404 page has %d h1 elements, want 1", got)
	}
	if strings.Contains(body, pageTestUnknownPath) || strings.Contains(body, pageTestUnknownQuery) {
		t.Errorf("404 page echoes the request path or query: %s", body)
	}
	for _, forbidden := range []string{scriptOpenTag, styleOpenTag, inlineStyleAttr} {
		if strings.Contains(body, forbidden) {
			t.Errorf("404 page contains forbidden inline markup %q", forbidden)
		}
	}
}

func TestPageFallbackKeepsAPIDelegation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		method     string
		path       string
		accept     string
		wantAPI    bool
		wantStatus int
	}{
		{name: "api unknown with html accept", method: http.MethodGet, path: "/api/v1/unknown", accept: "text/html", wantAPI: true, wantStatus: http.StatusAccepted},
		{name: "health with html accept", method: http.MethodGet, path: "/health", accept: "text/html", wantAPI: true, wantStatus: http.StatusAccepted},
		{name: "missing without accept", method: http.MethodGet, path: "/missing-page", wantAPI: true, wantStatus: http.StatusAccepted},
		{name: "missing with json accept", method: http.MethodGet, path: "/missing-page", accept: "application/json", wantAPI: true, wantStatus: http.StatusAccepted},
		{name: "post missing with html accept", method: http.MethodPost, path: "/missing-page", accept: "text/html", wantAPI: true, wantStatus: http.StatusAccepted},
		{name: "head missing with html accept", method: http.MethodHead, path: "/missing-page", accept: "text/html", wantStatus: http.StatusNotFound},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			captured := &capturedAPIRequest{}
			handler := NewHandler(newStubAPIHandler(captured), false, discardWebLogger())

			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}

			if tc.wantAPI {
				if !captured.called {
					t.Fatal("API handler was not called")
				}
				if got := rec.Header().Get("Content-Type"); got != "application/json" {
					t.Errorf("API Content-Type = %q, want application/json", got)
				}
				if got := rec.Header().Get("X-API-Handler"); got != "true" {
					t.Errorf("API response header lost: %q", got)
				}
				if got := rec.Header().Get("Content-Security-Policy"); got != "" {
					t.Errorf("API response has web CSP %q", got)
				}
				return
			}

			if captured.called {
				t.Error("API handler was called for the HTML 404 page")
			}
			if got := rec.Header().Get("Content-Type"); got != pageHTMLContentType {
				t.Errorf("Content-Type = %q, want %q", got, pageHTMLContentType)
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != expectedCSP {
				t.Errorf("Content-Security-Policy = %q, want %q", got, expectedCSP)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
		})
	}
}

func TestAPIDelegationIsUnchanged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		method     string
		path       string
		query      string
		body       string
		wantHeader string
	}{
		{name: "health", method: http.MethodGet, path: "/health", wantHeader: "X-Request-Health"},
		{name: "api login", method: http.MethodPost, path: "/api/v1/auth/login", body: `{"username":"a","password":"b"}`, wantHeader: "X-Request-Login"},
		{name: "unknown path", method: http.MethodGet, path: pageTestUnknownPath, query: pageTestUnknownQuery, wantHeader: "X-Request-Unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			captured := &capturedAPIRequest{}
			handler := NewHandler(newStubAPIHandler(captured), false, discardWebLogger())

			url := tc.path
			if tc.query != "" {
				url += "?" + tc.query
			}
			req := httptest.NewRequest(tc.method, url, strings.NewReader(tc.body))
			req.Header.Set(tc.wantHeader, "present")
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if !captured.called {
				t.Fatalf("API handler was not called for %s %s", tc.method, url)
			}
			if captured.method != tc.method {
				t.Errorf("API method = %q, want %q", captured.method, tc.method)
			}
			if captured.path != tc.path {
				t.Errorf("API path = %q, want %q", captured.path, tc.path)
			}
			if captured.rawQuery != tc.query {
				t.Errorf("API query = %q, want %q", captured.rawQuery, tc.query)
			}
			if captured.body != tc.body {
				t.Errorf("API body = %q, want %q", captured.body, tc.body)
			}
			if got := captured.header.Get(tc.wantHeader); got != "present" {
				t.Errorf("API did not receive request header %s", tc.wantHeader)
			}

			if rec.Code != http.StatusAccepted {
				t.Errorf("API status = %d, want 202", rec.Code)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("API Content-Type = %q, want application/json", got)
			}
			if got := rec.Header().Get("X-API-Handler"); got != "true" {
				t.Errorf("API response header lost: %q", got)
			}
			if rec.Body.String() != `{"api":"ok"}` {
				t.Errorf("API body changed: %q", rec.Body.String())
			}
		})
	}
}

func TestAPIDelegationKeepsRemoteAddr(t *testing.T) {
	t.Parallel()

	captured := &capturedAPIRequest{}
	handler := NewHandler(newStubAPIHandler(captured), false, discardWebLogger())

	const remoteAddr = "203.0.113.44:5555"
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(`{"username":"alice_01","password":"correct horse battery"}`))
	req.RemoteAddr = remoteAddr
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if !captured.called || captured.path != "/api/v1/auth/register" {
		t.Fatalf("API was not called for delegated register request: %+v", captured)
	}
	if captured.remoteAddr != remoteAddr {
		t.Errorf("API RemoteAddr = %q, want original client address %q", captured.remoteAddr, remoteAddr)
	}
	if got := captured.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("API Content-Type = %q, want application/json", got)
	}
}

func TestSecurityHeadersOnWebResponses(t *testing.T) {
	t.Parallel()

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	handler := NewHandler(newStubAPIHandler(&capturedAPIRequest{}), false, discardWebLogger())

	tests := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{name: "home", path: "/", wantStatus: http.StatusOK},
		{name: "login", path: "/login", wantStatus: http.StatusOK},
		{name: "register", path: "/register", wantStatus: http.StatusOK},
		{name: "history", path: "/history", wantStatus: http.StatusOK},
		{name: "stats", path: "/stats", wantStatus: http.StatusOK},
		{name: "css asset", path: "/assets/" + manifest.version + "/css/app.css", wantStatus: http.StatusOK},
		{name: "font asset", path: "/assets/" + manifest.version + "/fonts/Inter-cyrillic.woff2", wantStatus: http.StatusOK},
		{name: "static 404", path: "/assets/" + manifest.version + "/css/missing.css", wantStatus: http.StatusNotFound},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var req *http.Request
			if isProtectedPage(tc.path) {
				req = webRequestWithSession(http.MethodGet, tc.path, nil)
			} else {
				req = httptest.NewRequest(http.MethodGet, tc.path, nil)
			}

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != expectedCSP {
				t.Errorf("Content-Security-Policy = %q, want %q", got, expectedCSP)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if got := rec.Header().Get("Referrer-Policy"); got != "same-origin" {
				t.Errorf("Referrer-Policy = %q, want same-origin", got)
			}
		})
	}
}

func TestSecurityHeadersNotAppliedToAPI(t *testing.T) {
	t.Parallel()

	handler := NewHandler(newStubAPIHandler(&capturedAPIRequest{}), false, discardWebLogger())

	for _, path := range []string{"/health", "/api/v1/auth/login"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		if got := rec.Header().Get("Content-Security-Policy"); got != "" {
			t.Errorf("API response %s has web CSP %q", path, got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "" {
			t.Errorf("API response %s has web nosniff header %q", path, got)
		}
		if got := rec.Header().Get("Referrer-Policy"); got != "" {
			t.Errorf("API response %s has web Referrer-Policy %q", path, got)
		}
	}
}
