package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"truscheck/internal/auth"
	"truscheck/internal/session"
)

type userIDContextKey struct{}

func userIDFromContext(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userIDContextKey{}).(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false
	}

	return id, true
}

type sessionLookup interface {
	GetByTokenHash(context.Context, string) (session.Session, error)
}

func requireAuth(sessions sessionLookup, now clock, logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values("Authorization")
		if len(values) != 1 {
			writeError(w, http.StatusUnauthorized, msgUnauthorized)
			return
		}

		token, ok := parseBearerToken(values[0])
		if !ok {
			writeError(w, http.StatusUnauthorized, msgUnauthorized)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), requestDBTimeout)
		found, err := sessions.GetByTokenHash(ctx, auth.HashToken(token))
		cancel()

		if errors.Is(err, session.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, msgUnauthorized)
			return
		}
		if err != nil {
			logger.Error("authentication failed", "error", err)
			writeError(w, http.StatusInternalServerError, msgInternalServerError)
			return
		}

		if found.UserID == uuid.Nil || !found.ExpiresAt.After(now()) {
			writeError(w, http.StatusUnauthorized, msgUnauthorized)
			return
		}

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userIDContextKey{}, found.UserID)))
	})
}

func parseBearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}

	if strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}

	return token, true
}
