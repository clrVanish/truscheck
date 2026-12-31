package web

import (
	"crypto/rand"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

type handlerOptions struct {
	cookieSecure bool
	now          func() time.Time
	random       io.Reader
	apiTimeout   time.Duration
	csrfKey      []byte
}

type webApp struct {
	api        apiCaller
	apiHandler http.Handler
	renderer   *pageRenderer
	cookies    cookieSettings
	csrf       *csrfManager
	assets     assetManifest
	logger     *slog.Logger
	now        func() time.Time
}

// NewHandler builds the web-layer handler around the existing JSON API handler.
// Web routes serve pages and embedded assets; every other request is delegated to
// apiHandler unchanged.
func NewHandler(apiHandler http.Handler, cookieSecure bool, logger *slog.Logger) http.Handler {
	app := newWebApp(apiHandler, handlerOptions{cookieSecure: cookieSecure}, logger)
	return app.routes()
}

func newWebApp(apiHandler http.Handler, opts handlerOptions, logger *slog.Logger) *webApp {
	assets, err := loadAssetManifest(assetsFS)
	if err != nil {
		panic(err)
	}

	renderer, err := newPageRenderer(templatesFS, assets, logger)
	if err != nil {
		panic(err)
	}

	now := opts.now
	if now == nil {
		now = time.Now
	}

	random := opts.random
	if random == nil {
		random = rand.Reader
	}

	apiTimeout := opts.apiTimeout
	if apiTimeout <= 0 {
		apiTimeout = apiCallTimeout
	}

	key := opts.csrfKey
	if len(key) == 0 {
		key, err = newCSRFKey(random)
		if err != nil {
			panic(err)
		}
	}

	cookies := cookieSettings{secure: opts.cookieSecure}

	return &webApp{
		api:        apiCaller{handler: apiHandler, timeout: apiTimeout},
		apiHandler: apiHandler,
		renderer:   renderer,
		cookies:    cookies,
		csrf: &csrfManager{
			key:      key,
			random:   random,
			cookies:  cookies,
			renderer: renderer,
			logger:   logger,
		},
		assets: assets,
		logger: logger,
		now:    now,
	}
}

func (a *webApp) routes() http.Handler {
	page := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, _ := pageDataFromContext(r.Context())
			data.Nav = name
			a.renderer.writePage(w, name, data)
		})
	}

	protected := func(name string) http.Handler {
		return securityHeaders(noStore(a.requirePageAuth(page(name))))
	}

	mux := http.NewServeMux()

	mux.Handle("GET /{$}", protected("home"))
	mux.Handle("GET /history", protected("history"))
	mux.Handle("GET /stats", protected("stats"))
	mux.Handle("GET /login", securityHeaders(noStore(a.loginPage())))
	mux.Handle("POST /login", securityHeaders(noStore(a.csrf.requirePreLoginCSRF(a.loginHandler()))))
	mux.Handle("GET /register", securityHeaders(noStore(a.registerPage())))
	mux.Handle("POST /logout", securityHeaders(noStore(a.csrf.requireSessionCSRF(a.logoutHandler()))))
	mux.Handle("/logout", securityHeaders(noStore(methodNotAllowed(http.MethodPost))))
	mux.Handle("GET /assets/{version}/{path...}", securityHeaders(newStaticHandler(a.assets)))
	mux.Handle("/", a.pageFallback())

	return mux
}

// pageFallback answers unknown browser page requests with the HTML 404 page and
// delegates everything else to the API handler unchanged.
func (a *webApp) pageFallback() http.Handler {
	notFound := securityHeaders(noStore(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		a.renderer.writePageStatus(w, http.StatusNotFound, "not-found", pageData{})
	})))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isHTMLPageRequest(r) {
			notFound.ServeHTTP(w, r)
			return
		}

		a.apiHandler.ServeHTTP(w, r)
	})
}

func isHTMLPageRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}

	return !isAPIPath(r.URL.Path) && acceptsHTML(r)
}

func isAPIPath(path string) bool {
	return path == "/health" || path == "/api" || strings.HasPrefix(path, "/api/")
}

func acceptsHTML(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}
