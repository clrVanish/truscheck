package web

import "net/http"

const assetCacheControl = "public, max-age=31536000, immutable"

func newStaticHandler(assets assetManifest) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version := r.PathValue("version")
		name := r.PathValue("path")

		file, ok := assets.files[name]
		if !ok || version != assets.version {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Content-Type", file.contentType)
		w.Header().Set("Cache-Control", assetCacheControl)
		w.WriteHeader(http.StatusOK)

		_, _ = w.Write(file.content)
	})
}
