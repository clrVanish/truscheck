package main

import (
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"truscheck/internal/auth"
	"truscheck/internal/checkin"
	"truscheck/internal/session"
	"truscheck/internal/user"
)

const healthPath = "/health"

func HealthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")

	_, _ = io.WriteString(w, "ok")
}

func newHandler(pool *pgxpool.Pool, cooldown time.Duration, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET "+healthPath, HealthHandler)
	mux.Handle("POST "+registerPath, newRegisterHandler(user.NewRepository(pool), auth.GenerateRecoveryCode, auth.HashPassword, auth.HashRecoveryCode, logger))
	mux.Handle("POST "+loginPath, newLoginHandler(user.NewRepository(pool), session.NewRepository(pool), auth.GenerateToken, auth.HashToken, auth.VerifyPassword, time.Now, logger))
	mux.Handle("POST "+checkInsPath, requireAuth(session.NewRepository(pool), time.Now, logger, newCheckInHandler(checkin.NewRepository(pool), cooldown, logger)))
	mux.Handle("GET "+currentCheckInPath, requireAuth(session.NewRepository(pool), time.Now, logger, newCurrentCheckInHandler(checkin.NewRepository(pool), logger)))
	mux.Handle("GET "+meCheckInsPath, requireAuth(session.NewRepository(pool), time.Now, logger, newCheckInHistoryHandler(checkin.NewRepository(pool), logger)))

	return mux
}
