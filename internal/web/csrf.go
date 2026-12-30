package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

const (
	csrfFormField       = "_csrf"
	csrfTokenBytes      = 32
	csrfCookieSeparator = "."
	maxFormBodyBytes    = 16 << 10

	csrfKindPreLogin = "pre"
	csrfKindSession  = "session"

	msgCSRFFailed = "web csrf failed"
)

type csrfManager struct {
	key      []byte
	random   io.Reader
	cookies  cookieSettings
	renderer *pageRenderer
	logger   *slog.Logger
}

func newCSRFKey(random io.Reader) ([]byte, error) {
	key := make([]byte, 32)
	if _, err := io.ReadFull(random, key); err != nil {
		return nil, err
	}

	return key, nil
}

func (m *csrfManager) newToken() (string, error) {
	token := make([]byte, csrfTokenBytes)
	if _, err := io.ReadFull(m.random, token); err != nil {
		return "", err
	}

	return base64.RawURLEncoding.EncodeToString(token), nil
}

func (m *csrfManager) signature(payload string) string {
	mac := hmac.New(sha256.New, m.key)
	_, _ = mac.Write([]byte(payload))

	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func csrfSignaturePayload(kind, token, accessToken string) string {
	if kind == csrfKindPreLogin {
		return csrfKindPreLogin + "|" + token
	}

	return csrfKindSession + "|" + token + "|" + accessToken
}

func (m *csrfManager) cookieValue(kind, token, accessToken string) string {
	return token + csrfCookieSeparator + m.signature(csrfSignaturePayload(kind, token, accessToken))
}

func (m *csrfManager) parseCookieValue(kind, raw, accessToken string) (string, bool) {
	token, signature, ok := strings.Cut(raw, csrfCookieSeparator)
	if !ok || token == "" || signature == "" {
		return "", false
	}

	expected := m.signature(csrfSignaturePayload(kind, token, accessToken))
	if !hmac.Equal([]byte(signature), []byte(expected)) {
		return "", false
	}

	return token, true
}

func (m *csrfManager) issuePreLogin(w http.ResponseWriter, r *http.Request) string {
	if cookie, err := r.Cookie(m.cookies.preLoginCSRFName()); err == nil {
		if token, ok := m.parseCookieValue(csrfKindPreLogin, cookie.Value, ""); ok {
			return token
		}
	}

	token, err := m.newToken()
	if err != nil {
		m.writeFailure(w, err)
		return ""
	}

	m.cookies.setCSRFCookie(w, m.cookies.preLoginCSRFName(), m.cookieValue(csrfKindPreLogin, token, ""))
	return token
}

func (m *csrfManager) sessionToken(w http.ResponseWriter, r *http.Request, accessToken string) string {
	if cookie, err := r.Cookie(m.cookies.sessionCSRFName()); err == nil {
		if token, ok := m.parseCookieValue(csrfKindSession, cookie.Value, accessToken); ok {
			return token
		}
	}

	token, err := m.newToken()
	if err != nil {
		m.writeFailure(w, err)
		return ""
	}

	m.cookies.setCSRFCookie(w, m.cookies.sessionCSRFName(), m.cookieValue(csrfKindSession, token, accessToken))
	return token
}

func (m *csrfManager) requirePreLoginCSRF(next http.Handler) http.Handler {
	return m.requireCSRF(next, csrfKindPreLogin)
}

func (m *csrfManager) requireSessionCSRF(next http.Handler) http.Handler {
	return m.requireCSRF(next, csrfKindSession)
}

func (m *csrfManager) requireCSRF(next http.Handler, kind string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBodyBytes)

		if !m.verify(r, kind) {
			m.renderer.writeErrorPage(w, http.StatusForbidden, errorPageData{
				Heading: msgCSRFHeading,
				Message: msgCSRFMessage,
			})
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (m *csrfManager) verify(r *http.Request, kind string) bool {
	if err := r.ParseForm(); err != nil {
		return false
	}

	formToken := r.PostForm.Get(csrfFormField)
	if formToken == "" {
		return false
	}

	cookieName := m.cookies.preLoginCSRFName()
	accessToken := ""

	if kind == csrfKindSession {
		cookieName = m.cookies.sessionCSRFName()
		sessionCookie, err := r.Cookie(m.cookies.sessionName())
		if err != nil || sessionCookie.Value == "" {
			return false
		}
		accessToken = sessionCookie.Value
	}

	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}

	cookieToken, ok := m.parseCookieValue(kind, cookie.Value, accessToken)
	if !ok {
		return false
	}

	return subtle.ConstantTimeCompare([]byte(cookieToken), []byte(formToken)) == 1
}

func (m *csrfManager) writeFailure(w http.ResponseWriter, err error) {
	m.logger.Error(msgCSRFFailed, "error", err)

	m.renderer.writeErrorPage(w, http.StatusInternalServerError, errorPageData{
		Heading: msgErrorHeading,
		Message: msgLoadFailedMessage,
	})
}
