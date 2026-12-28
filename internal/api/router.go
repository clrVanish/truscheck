package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"truscheck/internal/auth"
	"truscheck/internal/checkin"
	"truscheck/internal/session"
	"truscheck/internal/user"
)

// NewHandler wires all HTTP routes of the service.
func NewHandler(pool *pgxpool.Pool, cooldown time.Duration, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	registerLimiter := newRateLimiter(authRateLimitRequests, authRateLimitWindow, time.Now)
	loginLimiter := newRateLimiter(authRateLimitRequests, authRateLimitWindow, time.Now)

	mux.HandleFunc("GET "+healthPath, HealthHandler)
	mux.Handle("POST "+registerPath, rateLimit(registerLimiter, newRegisterHandler(user.NewRepository(pool), auth.GenerateRecoveryCode, auth.HashPassword, auth.HashRecoveryCode, logger)))
	mux.Handle("POST "+loginPath, rateLimit(loginLimiter, newLoginHandler(user.NewRepository(pool), session.NewRepository(pool), auth.GenerateToken, auth.HashToken, auth.VerifyPassword, time.Now, logger)))
	mux.Handle("POST "+logoutPath, requireAuth(session.NewRepository(pool), time.Now, logger, newLogoutHandler(session.NewRepository(pool), logger)))
	mux.Handle("POST "+checkInsPath, requireAuth(session.NewRepository(pool), time.Now, logger, newCheckInHandler(checkin.NewRepository(pool), cooldown, logger)))
	mux.Handle("GET "+currentCheckInPath, requireAuth(session.NewRepository(pool), time.Now, logger, newCurrentCheckInHandler(checkin.NewRepository(pool), cooldown, logger)))
	mux.Handle("GET "+mePath, requireAuth(session.NewRepository(pool), time.Now, logger, newCurrentUserHandler(user.NewRepository(pool), logger)))
	mux.Handle("GET "+meCheckInsPath, requireAuth(session.NewRepository(pool), time.Now, logger, newCheckInHistoryHandler(checkin.NewRepository(pool), logger)))
	mux.Handle("GET "+statsPath, requireAuth(session.NewRepository(pool), time.Now, logger, newStatsHandler(checkin.NewRepository(pool), logger)))

	return mux
}
