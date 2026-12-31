package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
)

const (
	htmlContentType  = "text/html; charset=utf-8"
	msgRenderFailed  = "web page render failed"
	msgInternalError = "internal server error"
)

//go:embed templates
var templatesFS embed.FS

var pageNames = []string{"home", "login", "register", "history", "stats", "error", "not-found"}

var pageLayouts = map[string]string{
	"home":      "app",
	"login":     "auth",
	"register":  "auth",
	"history":   "app",
	"stats":     "app",
	"error":     "auth",
	"not-found": "auth",
}

type pageData struct {
	User      *pageUser
	CSRF      string
	LoginNote string
	Nav       string
}

type pageUser struct {
	ID       string
	Username string
	City     string
}

type errorPageData struct {
	Heading   string
	Message   string
	RetryPath string
}

type pageRenderer struct {
	pages  map[string]*template.Template
	logger *slog.Logger
}

func newPageRenderer(fsys fs.FS, assets assetManifest, logger *slog.Logger) (*pageRenderer, error) {
	funcs := template.FuncMap{"asset": assets.url}

	pages := make(map[string]*template.Template, len(pageNames))
	for _, name := range pageNames {
		tmpl, err := template.New("base").Funcs(funcs).ParseFS(
			fsys,
			"templates/base.html",
			"templates/partials/icons.html",
			"templates/layouts/"+pageLayouts[name]+".html",
			"templates/pages/"+name+".html",
		)
		if err != nil {
			return nil, fmt.Errorf("web: parse page %q: %w", name, err)
		}

		pages[name] = tmpl
	}

	return &pageRenderer{pages: pages, logger: logger}, nil
}

func (r *pageRenderer) writePage(w http.ResponseWriter, page string, data any) {
	r.writePageStatus(w, http.StatusOK, page, data)
}

func (r *pageRenderer) writePageStatus(w http.ResponseWriter, status int, page string, data any) {
	tmpl, ok := r.pages[page]
	if !ok {
		r.logger.Error(msgRenderFailed, "error", fmt.Errorf("web: unknown page %q", page))
		http.Error(w, msgInternalError, http.StatusInternalServerError)
		return
	}

	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "base", data); err != nil {
		r.logger.Error(msgRenderFailed, "error", err)
		http.Error(w, msgInternalError, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", htmlContentType)
	w.WriteHeader(status)

	_, _ = w.Write(buf.Bytes())
}

func (r *pageRenderer) writeErrorPage(w http.ResponseWriter, status int, data errorPageData) {
	r.writePageStatus(w, status, "error", data)
}
