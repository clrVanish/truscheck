package web

import (
	"net/http"
	"net/url"
	"strings"
)

const (
	loginPath    = "/login"
	logoutPath   = "/logout"
	registerPath = "/register"

	loginExpiredParam    = "expired"
	loginExpiredValue    = "1"
	loginExpiredLocation = "/login?expired=1"

	msgCSRFHeading           = "Запрос отклонён"
	msgCSRFMessage           = "Обновите страницу и попробуйте ещё раз."
	msgErrorHeading          = "Что-то пошло не так"
	msgLoadFailedMessage     = "Не удалось загрузить страницу. Попробуйте ещё раз."
	msgLogoutFailedMessage   = "Не удалось выйти. Попробуйте ещё раз."
	msgLoginFailedMessage    = "Не удалось войти. Попробуйте ещё раз."
	msgSessionExpiredMessage = "Сессия истекла. Войдите снова."
	msgRetryText             = "Повторить"
)

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func redirectSeeOther(w http.ResponseWriter, location string) {
	if !isInternalPath(location) {
		location = loginPath
	}

	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusSeeOther)
}

func isInternalPath(location string) bool {
	if !strings.HasPrefix(location, "/") || strings.HasPrefix(location, "//") {
		return false
	}

	for _, char := range location {
		if char == '\\' || char < 0x20 || char == 0x7f {
			return false
		}
	}

	parsed, err := url.Parse(location)
	if err != nil {
		return false
	}

	return parsed.Scheme == "" && parsed.Host == "" && parsed.User == nil && parsed.Opaque == ""
}
