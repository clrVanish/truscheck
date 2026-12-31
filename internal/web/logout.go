package web

import (
	"fmt"
	"net/http"
)

const (
	msgLogoutFailed    = "web logout failed"
	clearSiteDataValue = `"cache", "cookies", "storage"`
)

func (a *webApp) logoutHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionCookie, err := r.Cookie(a.cookies.sessionName())
		if err != nil || sessionCookie.Value == "" {
			a.renderer.writeErrorPage(w, http.StatusForbidden, errorPageData{
				Heading: msgCSRFHeading,
				Message: msgCSRFMessage,
			})
			return
		}

		resp, err := a.api.do(r.Context(), webAPIRequest{
			method:      http.MethodPost,
			path:        apiLogoutPath,
			bearerToken: sessionCookie.Value,
			remoteAddr:  r.RemoteAddr,
		})
		if err != nil {
			a.logoutFailed(w, err)
			return
		}

		switch resp.status {
		case http.StatusNoContent, http.StatusUnauthorized:
			a.cookies.clearSessionCookie(w)
			a.cookies.clearSessionCSRFCookie(w)
			w.Header().Set("Clear-Site-Data", clearSiteDataValue)
			redirectSeeOther(w, loginPath)
		default:
			a.logoutFailed(w, fmt.Errorf("web: logout returned status %d", resp.status))
		}
	})
}

func (a *webApp) logoutFailed(w http.ResponseWriter, err error) {
	a.logger.Error(msgLogoutFailed, "error", err)

	a.renderer.writeErrorPage(w, http.StatusInternalServerError, errorPageData{
		Heading:   msgErrorHeading,
		Message:   msgLogoutFailedMessage,
		RetryPath: "/",
	})
}

func methodNotAllowed(allow string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", allow)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
	})
}
