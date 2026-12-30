package web

import (
	"bytes"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func discardWebLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNewPageRendererRejectsBrokenTemplate(t *testing.T) {
	t.Parallel()

	broken := fstest.MapFS{
		"templates/base.html":           {Data: []byte("{{define \"base\"}}{{")},
		"templates/partials/icons.html": {Data: []byte("")},
		"templates/pages/home.html":     {Data: []byte("")},
		"templates/pages/login.html":    {Data: []byte("")},
		"templates/pages/register.html": {Data: []byte("")},
		"templates/pages/history.html":  {Data: []byte("")},
		"templates/pages/stats.html":    {Data: []byte("")},
	}

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	if _, err := newPageRenderer(broken, manifest, discardWebLogger()); err == nil {
		t.Fatal("newPageRenderer() error = nil, want parse error")
	}
}

func TestNewPageRendererMissingPageFails(t *testing.T) {
	t.Parallel()

	missingPage := fstest.MapFS{
		"templates/base.html":           {Data: []byte("{{define \"base\"}}{{template \"title\" .}}{{end}}")},
		"templates/partials/icons.html": {Data: []byte("")},
	}

	manifest, err := loadAssetManifest(assetsFS)
	if err != nil {
		t.Fatalf("loadAssetManifest() error = %v", err)
	}

	if _, err := newPageRenderer(missingPage, manifest, discardWebLogger()); err == nil {
		t.Fatal("newPageRenderer() error = nil, want missing page error")
	}
}

func TestPageRendererMissingPageLogsAndReturns500(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	renderer := &pageRenderer{
		pages:  map[string]*template.Template{},
		logger: slog.New(slog.NewJSONHandler(&logs, nil)),
	}

	rec := httptest.NewRecorder()
	renderer.handler("home").ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if !strings.Contains(logs.String(), msgRenderFailed) {
		t.Errorf("missing render failure log: %s", logs.String())
	}
}

func TestPageRendererExecutionErrorLogsNeutralMessage(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	broken, err := template.New("base").Parse(`{{define "base"}}{{template "missing" .}}{{end}}`)
	if err != nil {
		t.Fatal(err)
	}
	renderer := &pageRenderer{
		pages:  map[string]*template.Template{"home": broken},
		logger: slog.New(slog.NewJSONHandler(&logs, nil)),
	}

	rec := httptest.NewRecorder()
	renderer.handler("home").ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if !strings.Contains(logs.String(), msgRenderFailed) {
		t.Errorf("missing render failure log: %s", logs.String())
	}
	if strings.Contains(logs.String(), `"page":`) {
		t.Errorf("render failure log must not contain page attribute: %s", logs.String())
	}
}
