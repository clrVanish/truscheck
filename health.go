package main

import (
	"io"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
)

const healthPath = "/health"

func HealthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")

	_, _ = io.WriteString(w, "ok")
}

func newHandler(pool *pgxpool.Pool) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET "+healthPath, HealthHandler)

	return mux
}
