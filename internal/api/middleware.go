package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/auth"
	"truscheck/internal/session"
)

const (
	authRateLimitRequests = 10
	authRateLimitWindow   = time.Minute
	rateLimitMaxEntries   = 1024

	msgTooManyRequests = "too many requests"
)

type userIDContextKey struct{}

func userIDFromContext(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userIDContextKey{}).(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false
	}

	return id, true
}

type tokenHashContextKey struct{}

func tokenHashFromContext(ctx context.Context) (string, bool) {
	hash, ok := ctx.Value(tokenHashContextKey{}).(string)
	if !ok || hash == "" {
		return "", false
	}

	return hash, true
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

		tokenHash := auth.HashToken(token)

		lookupCtx, cancel := context.WithTimeout(r.Context(), requestDBTimeout)
		found, err := sessions.GetByTokenHash(lookupCtx, tokenHash)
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

		nextCtx := context.WithValue(r.Context(), userIDContextKey{}, found.UserID)
		nextCtx = context.WithValue(nextCtx, tokenHashContextKey{}, tokenHash)
		next.ServeHTTP(w, r.WithContext(nextCtx))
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

type rateLimitEntry struct {
	windowStart time.Time
	count       int
}

type rateLimiter struct {
	mu       sync.Mutex
	requests int
	window   time.Duration
	now      clock
	entries  map[string]rateLimitEntry
}

func newRateLimiter(requests int, window time.Duration, now clock) *rateLimiter {
	return &rateLimiter{
		requests: requests,
		window:   window,
		now:      now,
		entries:  make(map[string]rateLimitEntry),
	}
}

func (l *rateLimiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	entry, ok := l.entries[key]

	if !ok && len(l.entries) >= rateLimitMaxEntries {
		l.purgeExpired(now)

		if len(l.entries) >= rateLimitMaxEntries {
			return false, l.window
		}
	}

	if !ok || now.Sub(entry.windowStart) >= l.window {
		entry = rateLimitEntry{windowStart: now}
	}

	if entry.count >= l.requests {
		return false, l.window - now.Sub(entry.windowStart)
	}

	entry.count++
	l.entries[key] = entry

	return true, 0
}

func (l *rateLimiter) purgeExpired(now time.Time) {
	for key, entry := range l.entries {
		if now.Sub(entry.windowStart) >= l.window {
			delete(l.entries, key)
		}
	}
}

func rateLimit(limiter *rateLimiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed, retryAfter := limiter.allow(clientIP(r))
		if !allowed {
			setRetryAfterHeader(w, retryAfter)
			writeError(w, http.StatusTooManyRequests, msgTooManyRequests)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}

	return host
}
