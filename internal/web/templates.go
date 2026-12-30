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

var pageNames = []string{"home", "login", "register", "history", "stats"}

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
			"templates/pages/"+name+".html",
		)
		if err != nil {
			return nil, fmt.Errorf("web: parse page %q: %w", name, err)
		}

		pages[name] = tmpl
	}

	return &pageRenderer{pages: pages, logger: logger}, nil
}

func (r *pageRenderer) handler(page string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		tmpl, ok := r.pages[page]
		if !ok {
			r.logger.Error(msgRenderFailed, "error", fmt.Errorf("web: unknown page %q", page))
			http.Error(w, msgInternalError, http.StatusInternalServerError)
			return
		}

		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "base", struct{}{}); err != nil {
			r.logger.Error(msgRenderFailed, "error", err)
			http.Error(w, msgInternalError, http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", htmlContentType)
		w.WriteHeader(http.StatusOK)

		_, _ = w.Write(buf.Bytes())
	})
}
