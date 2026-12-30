package web

import (
	"net/http"
	"time"
)

const (
	sessionCookieName            = "truscheck_session"
	secureSessionCookieName      = "__Host-truscheck_session"
	preLoginCSRFCookieName       = "truscheck_csrf"
	securePreLoginCSRFCookieName = "__Host-truscheck_csrf"
	sessionCSRFCookieName        = "truscheck_session_csrf"
	secureSessionCSRFCookieName  = "__Host-truscheck_session_csrf"
	sessionMaxAgeCap             = 24 * time.Hour
	cookiePath                   = "/"
	sessionMaxAgeCapSeconds      = int(sessionMaxAgeCap / time.Second)
	minSessionCookieMaxAge       = 1
	sessionCookieClearingMaxAge  = -1
)

type cookieSettings struct {
	secure bool
}

func (s cookieSettings) cookieName(plain, hostPrefixed string) string {
	if s.secure {
		return hostPrefixed
	}

	return plain
}

func (s cookieSettings) sessionName() string {
	return s.cookieName(sessionCookieName, secureSessionCookieName)
}

func (s cookieSettings) preLoginCSRFName() string {
	return s.cookieName(preLoginCSRFCookieName, securePreLoginCSRFCookieName)
}

func (s cookieSettings) sessionCSRFName() string {
	return s.cookieName(sessionCSRFCookieName, secureSessionCSRFCookieName)
}

func sessionCookieMaxAge(expiresAt, now time.Time) int {
	remaining := expiresAt.Sub(now)
	if remaining <= 0 {
		return 0
	}

	seconds := int(remaining / time.Second)
	if seconds < minSessionCookieMaxAge {
		seconds = minSessionCookieMaxAge
	}
	if seconds > sessionMaxAgeCapSeconds {
		seconds = sessionMaxAgeCapSeconds
	}

	return seconds
}

func (s cookieSettings) newCookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     cookiePath,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
	}
}

func (s cookieSettings) setSessionCookie(w http.ResponseWriter, token string, expiresAt, now time.Time) {
	http.SetCookie(w, s.newCookie(s.sessionName(), token, sessionCookieMaxAge(expiresAt, now)))
}

func (s cookieSettings) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, s.newCookie(s.sessionName(), "", sessionCookieClearingMaxAge))
}

func (s cookieSettings) setCSRFCookie(w http.ResponseWriter, name, value string) {
	http.SetCookie(w, s.newCookie(name, value, 0))
}

func (s cookieSettings) clearSessionCSRFCookie(w http.ResponseWriter) {
	http.SetCookie(w, s.newCookie(s.sessionCSRFName(), "", sessionCookieClearingMaxAge))
}
