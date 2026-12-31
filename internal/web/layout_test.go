package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	appHeaderMarkup      = `<header class="app-header">`
	appBrandMarkup       = `<a class="app-header__brand" href="/">Truscheck</a>`
	desktopNavOpen       = `<nav class="app-nav" aria-label="Основная навигация">`
	mobileNavOpen        = `<nav class="app-mobile-nav" aria-label="Основная навигация">`
	logoutFormMarkup     = `<form class="logout-form" method="post" action="/logout">`
	logoutButtonMarkup   = `<button class="logout-button" type="submit" aria-label="Выйти" title="Выйти">`
	logoutIconPathMarker = `d="M10 4H5a1 1 0 0 0-1 1v14a1 1 0 0 0 1 1h5"`
	profileNameOpen      = `<span class="app-profile__name">`
	authCardMarkup       = `<div class="auth-card">`
	ariaCurrentPage      = `aria-current="page"`
)

// markupBlock returns the slice of body that starts at open and ends after
// the first close tag following it.
func markupBlock(t *testing.T, body, open, closeTag string) string {
	t.Helper()

	start := strings.Index(body, open)
	if start < 0 {
		t.Fatalf("body does not contain %q: %s", open, body)
	}

	end := strings.Index(body[start:], closeTag)
	if end < 0 {
		t.Fatalf("body does not close %q with %q: %s", open, closeTag, body)
	}

	return body[start : start+end+len(closeTag)]
}

func sessionCSRFResponseToken(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()

	cookie := findCookie(rec.Result().Cookies(), sessionCSRFCookieName)
	if cookie == nil {
		t.Fatalf("session CSRF cookie not set: %q", rec.Header().Values("Set-Cookie"))
	}

	token, _, ok := strings.Cut(cookie.Value, csrfCookieSeparator)
	if !ok || token == "" {
		t.Fatalf("malformed session CSRF cookie %q", cookie.Value)
	}

	return token
}

func TestAppLayoutHeaderAndNavigation(t *testing.T) {
	t.Parallel()

	const sessionToken = "session-token-value"

	tests := []struct {
		name       string
		path       string
		activeHref string
		activeText string
		mobileWant []string
		mobileNot  []string
	}{
		{
			name:       "home",
			path:       "/",
			activeHref: "/",
			activeText: "Отметка",
			mobileWant: []string{`href="/history">История</a>`, `href="/stats">Статистика</a>`},
			mobileNot:  []string{`href="/">Назад</a>`},
		},
		{
			name:       "history",
			path:       "/history",
			activeHref: "/history",
			activeText: "История",
			mobileWant: []string{`href="/">Назад</a>`},
			mobileNot:  []string{`href="/history">История</a>`, `href="/stats">Статистика</a>`},
		},
		{
			name:       "stats",
			path:       "/stats",
			activeHref: "/stats",
			activeText: "Статистика",
			mobileWant: []string{`href="/">Назад</a>`},
			mobileNot:  []string{`href="/history">История</a>`, `href="/stats">Статистика</a>`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			api := &stubAPI{}
			handler := newTestWebApp(t, api, handlerOptions{}, nil).routes()

			req := withSessionCookie(httptest.NewRequest(http.MethodGet, tc.path, nil), sessionToken)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}

			body := rec.Body.String()

			if !strings.Contains(body, skipLinkMarkup) {
				t.Errorf("page does not contain skip-link: %s", body)
			}
			if !strings.Contains(body, appHeaderMarkup) {
				t.Errorf("page does not contain app header: %s", body)
			}
			if !strings.Contains(body, appBrandMarkup) {
				t.Errorf("page does not contain brand link: %s", body)
			}

			nav := markupBlock(t, body, desktopNavOpen, "</nav>")
			for _, want := range []string{
				`<a class="app-nav__link" href="/"`,
				`<a class="app-nav__link" href="/history"`,
				`<a class="app-nav__link" href="/stats"`,
				">Отметка</a>",
				">История</a>",
				">Статистика</a>",
			} {
				if !strings.Contains(nav, want) {
					t.Errorf("desktop nav does not contain %q: %s", want, nav)
				}
			}

			if got := strings.Count(body, ariaCurrentPage); got != 1 {
				t.Errorf("page has %d aria-current=\"page\" attributes, want 1", got)
			}
			activeLink := `<a class="app-nav__link" href="` + tc.activeHref + `" aria-current="page">` + tc.activeText + `</a>`
			if !strings.Contains(nav, activeLink) {
				t.Errorf("desktop nav does not mark the current route with %q: %s", activeLink, nav)
			}

			if !strings.Contains(body, profileNameOpen+"alice</span>") {
				t.Errorf("page does not contain the username in the profile block: %s", body)
			}

			form := markupBlock(t, body, logoutFormMarkup, "</form>")
			csrfToken := sessionCSRFResponseToken(t, rec)
			if !strings.Contains(form, `<input type="hidden" name="_csrf" value="`+csrfToken+`">`) {
				t.Errorf("logout form does not contain the hidden CSRF token: %s", form)
			}
			if !strings.Contains(form, logoutButtonMarkup) {
				t.Errorf("logout form does not contain the logout button: %s", form)
			}
			if !strings.Contains(form, `<svg class="icon"`) || !strings.Contains(form, logoutIconPathMarker) {
				t.Errorf("logout button does not contain the line exit icon: %s", form)
			}
			if !strings.Contains(form, `aria-hidden="true"`) {
				t.Errorf("logout icon is not hidden from assistive technology: %s", form)
			}

			mobileNav := markupBlock(t, body, mobileNavOpen, "</nav>")
			for _, want := range tc.mobileWant {
				if !strings.Contains(mobileNav, want) {
					t.Errorf("mobile nav does not contain %q: %s", want, mobileNav)
				}
			}
			for _, absent := range tc.mobileNot {
				if strings.Contains(mobileNav, absent) {
					t.Errorf("mobile nav contains %q, want absent: %s", absent, mobileNav)
				}
			}
			if got := strings.Count(body, mobileNavOpen); got != 1 {
				t.Errorf("page has %d mobile nav blocks, want 1", got)
			}

			if got := strings.Count(body, "<h1"); got != 1 {
				t.Errorf("page has %d h1 elements, want 1", got)
			}
			for _, forbidden := range []string{scriptOpenTag, styleOpenTag, inlineStyleAttr} {
				if strings.Contains(body, forbidden) {
					t.Errorf("page contains forbidden inline markup %q", forbidden)
				}
			}
			if strings.Contains(body, sessionToken) {
				t.Error("page body leaks the session access token")
			}
			if got := strings.Count(body, csrfToken); got != 1 {
				t.Errorf("CSRF token appears %d times in the body, want once in the hidden form field", got)
			}
		})
	}
}

func TestAuthLayoutHasNoAppChrome(t *testing.T) {
	t.Parallel()

	for _, path := range []string{loginPath, registerPath} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			handler := newTestWebApp(t, &stubAPI{}, handlerOptions{}, nil).routes()

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}

			body := rec.Body.String()
			for _, want := range []string{authCardMarkup, mainLandmarkMarkup, skipLinkMarkup} {
				if !strings.Contains(body, want) {
					t.Errorf("auth page does not contain %q: %s", want, body)
				}
			}
			for _, absent := range []string{"<header", `action="/logout"`, "app-nav", "app-profile", "logout-button"} {
				if strings.Contains(body, absent) {
					t.Errorf("auth page contains app chrome %q: %s", absent, body)
				}
			}
			if got := strings.Count(body, "<h1"); got != 1 {
				t.Errorf("auth page has %d h1 elements, want 1", got)
			}
		})
	}
}

func TestAppLayoutUsernameEscapingAndLength(t *testing.T) {
	t.Parallel()

	t.Run("escaping", func(t *testing.T) {
		t.Parallel()

		api := &stubAPI{respond: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"id":"6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60","username":"\u003cscript\u003ealert(1)\u003c/script\u003e","city":"Москва"}`)
		}}
		handler := newTestWebApp(t, api, handlerOptions{}, nil).routes()

		req := withSessionCookie(httptest.NewRequest(http.MethodGet, "/", nil), "session-token-value")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}

		body := rec.Body.String()
		if strings.Contains(body, scriptOpenTag) {
			t.Errorf("page contains an unescaped script tag: %s", body)
		}
		if !strings.Contains(body, profileNameOpen+`&lt;script&gt;alert(1)&lt;/script&gt;</span>`) {
			t.Errorf("username is not escaped in the profile block: %s", body)
		}
	})

	t.Run("32 character username", func(t *testing.T) {
		t.Parallel()

		longUsername := strings.Repeat("a", 32)
		api := &stubAPI{respond: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"id":"6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60","username":"`+longUsername+`","city":"Москва"}`)
		}}
		handler := newTestWebApp(t, api, handlerOptions{}, nil).routes()

		req := withSessionCookie(httptest.NewRequest(http.MethodGet, "/", nil), "session-token-value")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}

		body := rec.Body.String()
		if !strings.Contains(body, profileNameOpen+longUsername+"</span>") {
			t.Errorf("profile block does not render the full 32 character username: %s", body)
		}
	})
}
