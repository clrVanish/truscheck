package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testPageFS(homeContent string) fstest.MapFS {
	pages := map[string]string{}
	for _, name := range pageNames {
		pages["templates/pages/"+name+".html"] = "{{define \"title\"}}t{{end}}{{define \"content\"}}page{{end}}"
	}
	pages["templates/pages/home.html"] = "{{define \"title\"}}t{{end}}{{define \"content\"}}" + homeContent + "{{end}}"

	fsys := fstest.MapFS{
		"templates/base.html":           {Data: []byte("{{define \"base\"}}{{template \"title\" .}}|{{template \"content\" .}}{{end}}")},
		"templates/partials/icons.html": {Data: []byte("")},
		"templates/layouts/auth.html":   {Data: []byte("{{define \"layout\"}}{{template \"content\" .}}{{end}}")},
		"templates/layouts/app.html":    {Data: []byte("{{define \"layout\"}}{{template \"content\" .}}{{end}}")},
	}
	for name, content := range pages {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}

	return fsys
}

func TestWriteErrorPage(t *testing.T) {
	t.Parallel()

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	renderer, err := newPageRenderer(templatesFS, manifest, discardWebLogger())
	if err != nil {
		t.Fatalf("newPageRenderer() error = %v", err)
	}

	tests := []struct {
		name       string
		status     int
		data       errorPageData
		wantLink   bool
		wantRetry  string
		wantAbsent []string
	}{
		{
			name:       "forbidden neutral page",
			status:     http.StatusForbidden,
			data:       errorPageData{Heading: msgCSRFHeading, Message: msgCSRFMessage},
			wantAbsent: []string{msgRetryText},
		},
		{
			name:       "server error with retry",
			status:     http.StatusInternalServerError,
			data:       errorPageData{Heading: msgErrorHeading, Message: msgLoadFailedMessage, RetryPath: "/history"},
			wantLink:   true,
			wantRetry:  `href="/history"`,
			wantAbsent: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			renderer.writeErrorPage(rec, tc.status, tc.data)

			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Content-Type"); got != htmlContentType {
				t.Errorf("Content-Type = %q, want %q", got, htmlContentType)
			}

			body := rec.Body.String()
			for _, want := range []string{"<h1>" + tc.data.Heading + "</h1>", "<p>" + tc.data.Message + "</p>", "<title>" + tc.data.Heading + " — Truscheck</title>", `<div class="auth-card">`, `<main id="main" class="page" tabindex="-1">`} {
				if !strings.Contains(body, want) {
					t.Errorf("body does not contain %q: %s", want, body)
				}
			}
			if strings.Contains(body, "<header") {
				t.Errorf("error page must not render the app header: %s", body)
			}
			if tc.wantLink {
				if !strings.Contains(body, msgRetryText) || !strings.Contains(body, tc.wantRetry) {
					t.Errorf("body does not contain retry link %q: %s", tc.wantRetry, body)
				}
			}
			for _, absent := range tc.wantAbsent {
				if strings.Contains(body, absent) {
					t.Errorf("body contains %q, want absent: %s", absent, body)
				}
			}
		})
	}
}

func TestRedirectSeeOther(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		location string
		want     string
	}{
		{name: "login", location: "/login", want: "/login"},
		{name: "login expired", location: "/login?expired=1", want: "/login?expired=1"},
		{name: "history", location: "/history", want: "/history"},
		{name: "home", location: "/", want: "/"},
		{name: "absolute url", location: "https://evil.example/login", want: "/login"},
		{name: "protocol relative", location: "//evil.example/login", want: "/login"},
		{name: "backslash after slash", location: `/\evil.example`, want: "/login"},
		{name: "backslash inside path", location: `/a\b`, want: "/login"},
		{name: "javascript scheme", location: "javascript:alert(1)", want: "/login"},
		{name: "relative path", location: "evil", want: "/login"},
		{name: "control character", location: "/login\nLocation: https://evil.example", want: "/login"},
		{name: "empty", location: "", want: "/login"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			redirectSeeOther(rec, tc.location)

			if rec.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want 303", rec.Code)
			}
			if got := rec.Header().Get("Location"); got != tc.want {
				t.Errorf("Location = %q, want %q", got, tc.want)
			}
			if rec.Body.Len() != 0 {
				t.Errorf("body = %q, want empty", rec.Body.String())
			}
		})
	}
}

func newWebTestLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, nil))
}
