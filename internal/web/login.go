package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const (
	msgLoginFailed = "web login failed"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginAPIResponse struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func (a *webApp) loginPage() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		note := ""
		if r.URL.Query().Get(loginExpiredParam) == loginExpiredValue {
			note = msgSessionExpiredMessage
		}

		a.renderLoginPage(w, r, http.StatusOK, note)
	})
}

func (a *webApp) renderLoginPage(w http.ResponseWriter, r *http.Request, status int, note string) {
	token := a.csrf.issuePreLogin(w, r)
	if token == "" {
		return
	}

	a.renderer.writePageStatus(w, status, "login", pageData{CSRF: token, LoginNote: note})
}

func (a *webApp) registerPage() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := a.csrf.issuePreLogin(w, r)
		if token == "" {
			return
		}

		a.renderer.writePage(w, "register", pageData{CSRF: token})
	})
}

func (a *webApp) loginHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := json.Marshal(loginRequest{
			Username: r.PostForm.Get("username"),
			Password: r.PostForm.Get("password"),
		})
		if err != nil {
			a.loginFailed(w, err)
			return
		}

		resp, err := a.api.do(r.Context(), webAPIRequest{
			method:     http.MethodPost,
			path:       apiLoginPath,
			body:       payload,
			remoteAddr: r.RemoteAddr,
		})
		if err != nil {
			a.loginFailed(w, err)
			return
		}

		switch resp.status {
		case http.StatusOK:
			a.completeLogin(w, r, resp.body)
		case http.StatusUnauthorized, http.StatusBadRequest:
			a.renderLoginPage(w, r, resp.status, msgLoginFailedMessage)
		case http.StatusTooManyRequests:
			if retryAfter := resp.header.Get("Retry-After"); retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			a.renderLoginPage(w, r, resp.status, msgLoginFailedMessage)
		default:
			a.loginFailed(w, fmt.Errorf("web: login returned status %d", resp.status))
		}
	})
}

func (a *webApp) completeLogin(w http.ResponseWriter, r *http.Request, body []byte) {
	var parsed loginAPIResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		a.loginFailed(w, fmt.Errorf("web: decode login response: %w", err))
		return
	}
	if parsed.AccessToken == "" {
		a.loginFailed(w, errors.New("web: login response has empty access token"))
		return
	}

	now := a.now()
	if !parsed.ExpiresAt.After(now) {
		a.loginFailed(w, errors.New("web: login response expires_at is not in the future"))
		return
	}

	csrfToken := a.csrf.sessionToken(w, r, parsed.AccessToken)
	if csrfToken == "" {
		return
	}

	a.cookies.setSessionCookie(w, parsed.AccessToken, parsed.ExpiresAt, now)
	redirectSeeOther(w, "/")
}

func (a *webApp) loginFailed(w http.ResponseWriter, err error) {
	a.logger.Error(msgLoginFailed, "error", err)

	a.renderer.writeErrorPage(w, http.StatusInternalServerError, errorPageData{
		Heading:   msgErrorHeading,
		Message:   msgLoginFailedMessage,
		RetryPath: loginPath,
	})
}
