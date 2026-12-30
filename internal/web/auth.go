package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const msgPageAuthFailed = "web page authentication failed"

type pageDataContextKey struct{}

func pageDataFromContext(ctx context.Context) (pageData, bool) {
	data, ok := ctx.Value(pageDataContextKey{}).(pageData)

	return data, ok
}

type meResponse struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	City     string `json:"city"`
}

func (a *webApp) requirePageAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionCookie, err := r.Cookie(a.cookies.sessionName())
		if err != nil || sessionCookie.Value == "" {
			redirectSeeOther(w, loginPath)
			return
		}

		token := sessionCookie.Value

		resp, err := a.api.do(r.Context(), webAPIRequest{
			method:      http.MethodGet,
			path:        apiMePath,
			bearerToken: token,
			remoteAddr:  r.RemoteAddr,
		})
		if err != nil {
			a.pageAuthFailed(w, r, err)
			return
		}

		switch resp.status {
		case http.StatusOK:
			var me meResponse
			if err := json.Unmarshal(resp.body, &me); err != nil {
				a.pageAuthFailed(w, r, fmt.Errorf("web: decode me response: %w", err))
				return
			}

			csrfToken := a.csrf.sessionToken(w, r, token)
			if csrfToken == "" {
				return
			}

			data := pageData{
				User: &pageUser{ID: me.ID, Username: me.Username, City: me.City},
				CSRF: csrfToken,
			}

			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), pageDataContextKey{}, data)))
		case http.StatusUnauthorized:
			a.cookies.clearSessionCookie(w)
			a.cookies.clearSessionCSRFCookie(w)
			redirectSeeOther(w, loginExpiredLocation)
		default:
			a.pageAuthFailed(w, r, fmt.Errorf("web: me returned status %d", resp.status))
		}
	})
}

func (a *webApp) pageAuthFailed(w http.ResponseWriter, r *http.Request, err error) {
	a.logger.Error(msgPageAuthFailed, "error", err)

	retryPath := ""
	if isInternalPath(r.URL.Path) {
		retryPath = r.URL.Path
	}

	a.renderer.writeErrorPage(w, http.StatusInternalServerError, errorPageData{
		Heading:   msgErrorHeading,
		Message:   msgLoadFailedMessage,
		RetryPath: retryPath,
	})
}
