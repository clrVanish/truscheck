package main

import (
	"io"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"truscheck/internal/auth"
	"truscheck/internal/user"
)

const healthPath = "/health"

func HealthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")

	_, _ = io.WriteString(w, "ok")
}

func newHandler(pool *pgxpool.Pool, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET "+healthPath, HealthHandler)
	mux.Handle("POST "+registerPath, newRegisterHandler(user.NewRepository(pool), auth.GenerateRecoveryCode, auth.HashPassword, auth.HashRecoveryCode, logger))

	return mux
}
