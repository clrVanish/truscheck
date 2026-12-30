package web

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type countingReader struct {
	mu   sync.Mutex
	next byte
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for i := range p {
		p[i] = c.next
		c.next++
	}

	return len(p), nil
}

func newTestCSRFManager(t *testing.T, logger io.Writer) *csrfManager {
	t.Helper()

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	renderer, err := newPageRenderer(templatesFS, manifest, discardWebLogger())
	if err != nil {
		t.Fatalf("newPageRenderer() error = %v", err)
	}

	var logWriter io.Writer = discardWebLoggerWriter{}
	if logger != nil {
		logWriter = logger
	}

	return &csrfManager{
		key:      bytes.Repeat([]byte{0x42}, 32),
		random:   &countingReader{next: 1},
		cookies:  cookieSettings{},
		renderer: renderer,
		logger:   newWebTestLogger(logWriter),
	}
}

type discardWebLoggerWriter struct{}

func (discardWebLoggerWriter) Write(b []byte) (int, error) { return len(b), nil }

func csrfCookieFromRecorder(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}

	t.Fatalf("cookie %q not set; Set-Cookie = %q", name, rec.Header().Values("Set-Cookie"))

	return nil
}

func TestCSRFPreLoginIssueAndReuse(t *testing.T) {
	t.Parallel()

	manager := newTestCSRFManager(t, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	token := manager.issuePreLogin(rec, req)

	if decoded, err := base64.RawURLEncoding.DecodeString(token); err != nil || len(decoded) != csrfTokenBytes {
		t.Fatalf("token %q is not %d random bytes in raw url base64: err=%v len=%d", token, csrfTokenBytes, err, len(decoded))
	}

	cookie := csrfCookieFromRecorder(t, rec, preLoginCSRFCookieName)
	cookieToken, _, ok := strings.Cut(cookie.Value, csrfCookieSeparator)
	if !ok || cookieToken != token {
		t.Errorf("cookie value = %q, want token %q + separator + signature", cookie.Value, token)
	}

	reuseRec := httptest.NewRecorder()
	reuseReq := httptest.NewRequest(http.MethodGet, "/login", nil)
	reuseReq.AddCookie(cookie)

	if got := manager.issuePreLogin(reuseRec, reuseReq); got != token {
		t.Errorf("reused token = %q, want %q", got, token)
	}
	if len(reuseRec.Result().Cookies()) != 0 {
		t.Errorf("reuse must not set a new cookie, got %q", reuseRec.Header().Values("Set-Cookie"))
	}

	for _, tc := range []struct {
		name  string
		value string
	}{
		{name: "tampered signature", value: token + ".AAAA"},
		{name: "malformed value", value: token},
		{name: "empty value", value: ""},
		{name: "tampered token", value: "AAAA." + strings.SplitN(cookie.Value, ".", 2)[1]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			badRec := httptest.NewRecorder()
			badReq := httptest.NewRequest(http.MethodGet, "/login", nil)
			badReq.AddCookie(&http.Cookie{Name: preLoginCSRFCookieName, Value: tc.value})

			got := manager.issuePreLogin(badRec, badReq)
			if got == "" || got == token {
				t.Errorf("token = %q, want a new token different from %q", got, token)
			}
			if len(badRec.Result().Cookies()) != 1 {
				t.Errorf("new cookie not set for invalid cookie value %q", tc.value)
			}
		})
	}
}

func TestCSRFSessionBinding(t *testing.T) {
	t.Parallel()

	manager := newTestCSRFManager(t, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	token := manager.sessionToken(rec, req, "access-token-a")

	cookie := csrfCookieFromRecorder(t, rec, sessionCSRFCookieName)
	if cookie.Name != sessionCSRFCookieName {
		t.Fatalf("cookie name = %q, want %q", cookie.Name, sessionCSRFCookieName)
	}

	reuseRec := httptest.NewRecorder()
	reuseReq := httptest.NewRequest(http.MethodGet, "/", nil)
	reuseReq.AddCookie(cookie)
	if got := manager.sessionToken(reuseRec, reuseReq, "access-token-a"); got != token {
		t.Errorf("reused session token = %q, want %q", got, token)
	}

	otherRec := httptest.NewRecorder()
	otherReq := httptest.NewRequest(http.MethodGet, "/", nil)
	otherReq.AddCookie(cookie)
	if got := manager.sessionToken(otherRec, otherReq, "access-token-b"); got == token {
		t.Error("session token for another access token must not be reused")
	}

	nextCalled := false
	handler := manager.requireSessionCSRF(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		nextCalled = true
	}))

	tests := []struct {
		name        string
		accessToken string
		wantNext    bool
	}{
		{name: "matching access token", accessToken: "access-token-a", wantNext: true},
		{name: "other access token", accessToken: "access-token-b", wantNext: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			nextCalled = false

			post := formRequest(http.MethodPost, "/logout", token, "203.0.113.5:1000")
			post.AddCookie(cookie)
			post.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tc.accessToken})

			postRec := httptest.NewRecorder()
			handler.ServeHTTP(postRec, post)

			if nextCalled != tc.wantNext {
				t.Errorf("next called = %v, want %v", nextCalled, tc.wantNext)
			}
			if !tc.wantNext && postRec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403", postRec.Code)
			}
		})
	}
}

func formRequest(method, target, token, remoteAddr string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(url.Values{csrfFormField: {token}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = remoteAddr

	return req
}

func TestCSRFMiddleware(t *testing.T) {
	t.Parallel()

	type setup struct {
		middleware func(http.Handler) http.Handler
		cookieName string
		kind       string
	}

	manager := newTestCSRFManager(t, nil)

	preRec := httptest.NewRecorder()
	preToken := manager.issuePreLogin(preRec, httptest.NewRequest(http.MethodGet, "/login", nil))
	preCookie := csrfCookieFromRecorder(t, preRec, preLoginCSRFCookieName)

	sessionRec := httptest.NewRecorder()
	sessionToken := manager.sessionToken(sessionRec, httptest.NewRequest(http.MethodGet, "/", nil), "access-token")
	sessionCookie := csrfCookieFromRecorder(t, sessionRec, sessionCSRFCookieName)

	allSetups := []setup{
		{middleware: manager.requirePreLoginCSRF, cookieName: preLoginCSRFCookieName, kind: csrfKindPreLogin},
		{middleware: manager.requireSessionCSRF, cookieName: sessionCSRFCookieName, kind: csrfKindSession},
	}

	for _, s := range allSetups {
		token := preToken
		cookie := preCookie
		if s.kind == csrfKindSession {
			token = sessionToken
			cookie = sessionCookie
		}

		makeRequest := func() *http.Request {
			req := formRequest(http.MethodPost, "/submit", token, "203.0.113.5:1000")
			req.AddCookie(cookie)
			if s.kind == csrfKindSession {
				req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "access-token"})
			}
			return req
		}

		t.Run(s.kind+"/valid", func(t *testing.T) {
			t.Parallel()

			nextCalled := false
			rec := httptest.NewRecorder()
			s.middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { nextCalled = true })).ServeHTTP(rec, makeRequest())

			if !nextCalled {
				t.Errorf("next not called for valid request, status = %d", rec.Code)
			}
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want 200", rec.Code)
			}
		})

		invalidCases := []struct {
			name     string
			onlyKind string
			mutate   func(*http.Request)
		}{
			{
				name: "missing token",
				mutate: func(r *http.Request) {
					body := strings.NewReader("")
					r.Body = io.NopCloser(body)
					r.ContentLength = 0
				},
			},
			{
				name: "wrong token",
				mutate: func(r *http.Request) {
					r.Body = io.NopCloser(strings.NewReader(url.Values{csrfFormField: {"wrong-token"}}.Encode()))
				},
			},
			{
				name:     "token only in query",
				onlyKind: csrfKindPreLogin,
				mutate: func(r *http.Request) {
					r.URL.RawQuery = url.Values{csrfFormField: {token}}.Encode()
					r.Body = io.NopCloser(strings.NewReader(""))
				},
			},
			{
				name: "missing cookie",
				mutate: func(r *http.Request) {
					if s.kind == csrfKindPreLogin {
						r.Header.Del("Cookie")
					} else {
						// remove only the CSRF cookie, keep the session cookie
						r.Header.Set("Cookie", (&http.Cookie{Name: sessionCookieName, Value: "access-token"}).String())
					}
				},
			},
			{
				name: "tampered cookie",
				mutate: func(r *http.Request) {
					req := r
					req.Header.Set("Cookie", (&http.Cookie{Name: s.cookieName, Value: "AAAA.BBBB"}).String())
					if s.kind == csrfKindSession {
						req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "access-token"})
					}
				},
			},
			{
				name: "wrong cookie kind",
				mutate: func(r *http.Request) {
					other := preCookie
					if s.kind == csrfKindPreLogin {
						other = sessionCookie
					}
					r.Header.Set("Cookie", (&http.Cookie{Name: s.cookieName, Value: other.Value}).String())
					if s.kind == csrfKindSession {
						r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "access-token"})
					}
				},
			},
			{
				name:     "body over limit",
				onlyKind: csrfKindPreLogin,
				mutate: func(r *http.Request) {
					values := url.Values{csrfFormField: {token}, "padding": {strings.Repeat("a", maxFormBodyBytes)}}
					r.Body = io.NopCloser(strings.NewReader(values.Encode()))
				},
			},
		}

		for _, tc := range invalidCases {
			if tc.onlyKind != "" && tc.onlyKind != s.kind {
				continue
			}

			t.Run(s.kind+"/"+tc.name, func(t *testing.T) {
				t.Parallel()

				req := makeRequest()
				tc.mutate(req)

				nextCalled := false
				rec := httptest.NewRecorder()
				s.middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { nextCalled = true })).ServeHTTP(rec, req)

				if nextCalled {
					t.Error("next called for invalid CSRF request")
				}
				if rec.Code != http.StatusForbidden {
					t.Errorf("status = %d, want 403", rec.Code)
				}
				if got := rec.Header().Get("Content-Type"); got != htmlContentType {
					t.Errorf("Content-Type = %q, want %q", got, htmlContentType)
				}
				body := rec.Body.String()
				for _, want := range []string{msgCSRFHeading, msgCSRFMessage} {
					if !strings.Contains(body, want) {
						t.Errorf("403 body does not contain %q: %s", want, body)
					}
				}
				if strings.Contains(body, token) {
					t.Errorf("403 body leaks CSRF token: %s", body)
				}
			})
		}
	}

	t.Run("session route without session cookie", func(t *testing.T) {
		t.Parallel()

		req := formRequest(http.MethodPost, "/logout", sessionToken, "203.0.113.5:1000")
		req.AddCookie(sessionCookie)

		nextCalled := false
		rec := httptest.NewRecorder()
		manager.requireSessionCSRF(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { nextCalled = true })).ServeHTTP(rec, req)

		if nextCalled {
			t.Error("next called without session cookie")
		}
		if rec.Code != http.StatusForbidden {
			t.Errorf("status = %d, want 403", rec.Code)
		}
	})
}

func TestCSRFRejectionIsNotLogged(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	manager := newTestCSRFManager(t, &logs)

	rec := httptest.NewRecorder()
	token := manager.issuePreLogin(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	cookie := csrfCookieFromRecorder(t, rec, preLoginCSRFCookieName)

	req := formRequest(http.MethodPost, "/login", token, "203.0.113.5:1000")
	req.AddCookie(cookie)
	req.Body = io.NopCloser(strings.NewReader(url.Values{csrfFormField: {"wrong"}}.Encode()))

	nextRec := httptest.NewRecorder()
	manager.requirePreLoginCSRF(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(nextRec, req)

	if nextRec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", nextRec.Code)
	}
	if strings.Contains(logs.String(), token) || strings.Contains(logs.String(), cookie.Value) {
		t.Errorf("CSRF rejection logged token/cookie: %s", logs.String())
	}
}
