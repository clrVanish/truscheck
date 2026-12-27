package api

import (
	"io"
	"net/http"
)

const healthPath = "/health"

// HealthHandler answers the liveness check with plain text "ok".
func HealthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")

	_, _ = io.WriteString(w, "ok")
}
