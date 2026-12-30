package web

import (
	"log/slog"
	"net/http"
)

// NewHandler builds the web-layer handler around the existing JSON API handler.
// Web routes serve pages and embedded assets; every other request is delegated to
// apiHandler unchanged.
func NewHandler(apiHandler http.Handler, logger *slog.Logger) http.Handler {
	assets, err := loadAssetManifest(assetsFS)
	if err != nil {
		panic(err)
	}

	renderer, err := newPageRenderer(templatesFS, assets, logger)
	if err != nil {
		panic(err)
	}

	mux := http.NewServeMux()

	mux.Handle("GET /{$}", securityHeaders(renderer.handler("home")))
	mux.Handle("GET /login", securityHeaders(renderer.handler("login")))
	mux.Handle("GET /register", securityHeaders(renderer.handler("register")))
	mux.Handle("GET /history", securityHeaders(renderer.handler("history")))
	mux.Handle("GET /stats", securityHeaders(renderer.handler("stats")))
	mux.Handle("GET /assets/{version}/{path...}", securityHeaders(newStaticHandler(assets)))
	mux.Handle("/", apiHandler)

	return mux
}
