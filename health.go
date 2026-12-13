package main

import (
	"io"
	"net/http"
)

const healthPath = "/health"

// HealthHandler responds with the health status of the application.
func HealthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")

	// A write error means the client has disconnected.
	_, _ = io.WriteString(w, "ok")
}

// newHandler creates the HTTP handler with application routes.
func newHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET "+healthPath, HealthHandler)

	return mux
}
