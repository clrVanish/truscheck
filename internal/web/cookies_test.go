package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func setCookieHeader(t *testing.T, set func(http.ResponseWriter)) (string, *http.Cookie) {
	t.Helper()

	rec := httptest.NewRecorder()
	set(rec)

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("Set-Cookie count = %d, want 1", len(cookies))
	}

	return rec.Header().Get("Set-Cookie"), cookies[0]
}

func TestSessionCookieMaxAge(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		expiresAt time.Time
		want      int
	}{
		{name: "capped at 24h", expiresAt: now.Add(25 * time.Hour), want: 86400},
		{name: "fraction floors", expiresAt: now.Add(23*time.Hour + 59*time.Minute + 59*time.Second + 400*time.Millisecond), want: 86399},
		{name: "sub-second positive is at least one", expiresAt: now.Add(500 * time.Millisecond), want: 1},
		{name: "expired", expiresAt: now, want: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := sessionCookieMaxAge(tc.expiresAt, now); got != tc.want {
				t.Errorf("sessionCookieMaxAge() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSetSessionCookie(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		secure     bool
		wantName   string
		wantMaxAge int
	}{
		{name: "plain", secure: false, wantName: "truscheck_session", wantMaxAge: 86399},
		{name: "secure", secure: true, wantName: "__Host-truscheck_session", wantMaxAge: 86399},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings := cookieSettings{secure: tc.secure}
			expiresAt := now.Add(23*time.Hour + 59*time.Minute + 59*time.Second + 400*time.Millisecond)

			raw, cookie := setCookieHeader(t, func(w http.ResponseWriter) {
				settings.setSessionCookie(w, "token-value", expiresAt, now)
			})

			if cookie.Name != tc.wantName {
				t.Errorf("cookie name = %q, want %q", cookie.Name, tc.wantName)
			}
			if cookie.Value != "token-value" {
				t.Errorf("cookie value = %q, want %q", cookie.Value, "token-value")
			}
			if cookie.Path != "/" {
				t.Errorf("cookie path = %q, want /", cookie.Path)
			}
			if !cookie.HttpOnly {
				t.Error("cookie HttpOnly = false, want true")
			}
			if cookie.Secure != tc.secure {
				t.Errorf("cookie Secure = %v, want %v", cookie.Secure, tc.secure)
			}
			if cookie.SameSite != http.SameSiteLaxMode {
				t.Errorf("cookie SameSite = %v, want Lax", cookie.SameSite)
			}
			if cookie.Domain != "" {
				t.Errorf("cookie Domain = %q, want empty", cookie.Domain)
			}
			if cookie.MaxAge != tc.wantMaxAge {
				t.Errorf("cookie MaxAge = %d, want %d", cookie.MaxAge, tc.wantMaxAge)
			}
			if !strings.Contains(raw, "Max-Age=86399") {
				t.Errorf("raw Set-Cookie = %q, want Max-Age=86399", raw)
			}
		})
	}
}

func TestClearSessionCookie(t *testing.T) {
	t.Parallel()

	for _, secure := range []bool{false, true} {
		settings := cookieSettings{secure: secure}

		raw, cookie := setCookieHeader(t, settings.clearSessionCookie)

		wantName := "truscheck_session"
		if secure {
			wantName = "__Host-truscheck_session"
		}

		if cookie.Name != wantName {
			t.Errorf("secure=%v cookie name = %q, want %q", secure, cookie.Name, wantName)
		}
		if cookie.Value != "" {
			t.Errorf("secure=%v cookie value = %q, want empty", secure, cookie.Value)
		}
		if cookie.MaxAge != -1 {
			t.Errorf("secure=%v cookie MaxAge = %d, want -1", secure, cookie.MaxAge)
		}
		if !strings.Contains(raw, "Max-Age=0") {
			t.Errorf("secure=%v raw Set-Cookie = %q, want Max-Age=0", secure, raw)
		}
		if cookie.Path != "/" || !cookie.HttpOnly || cookie.Secure != secure || cookie.SameSite != http.SameSiteLaxMode {
			t.Errorf("secure=%v clear cookie attributes wrong: %+v", secure, cookie)
		}
		if cookie.Domain != "" {
			t.Errorf("secure=%v clear cookie Domain = %q, want empty", secure, cookie.Domain)
		}
	}
}

func TestSetCSRFCookie(t *testing.T) {
	t.Parallel()

	for _, secure := range []bool{false, true} {
		settings := cookieSettings{secure: secure}
		name := settings.preLoginCSRFName()

		raw, cookie := setCookieHeader(t, func(w http.ResponseWriter) {
			settings.setCSRFCookie(w, name, "csrf-value")
		})

		wantName := "truscheck_csrf"
		if secure {
			wantName = "__Host-truscheck_csrf"
		}

		if cookie.Name != wantName {
			t.Errorf("secure=%v cookie name = %q, want %q", secure, cookie.Name, wantName)
		}
		if cookie.Value != "csrf-value" {
			t.Errorf("secure=%v cookie value = %q, want csrf-value", secure, cookie.Value)
		}
		if cookie.Path != "/" || !cookie.HttpOnly || cookie.Secure != secure || cookie.SameSite != http.SameSiteLaxMode {
			t.Errorf("secure=%v csrf cookie attributes wrong: %+v", secure, cookie)
		}
		if cookie.Domain != "" {
			t.Errorf("secure=%v csrf cookie Domain = %q, want empty", secure, cookie.Domain)
		}
		if cookie.MaxAge != 0 || strings.Contains(raw, "Max-Age") {
			t.Errorf("secure=%v csrf cookie MaxAge = %d, raw = %q, want no Max-Age", secure, cookie.MaxAge, raw)
		}
	}
}
