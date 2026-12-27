package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"truscheck/internal/auth"
	"truscheck/internal/config"
	"truscheck/internal/session"
)

type stubSessionLookup struct {
	calls   []string
	session session.Session
	err     error
}

func (s *stubSessionLookup) GetByTokenHash(_ context.Context, tokenHash string) (session.Session, error) {
	s.calls = append(s.calls, tokenHash)

	if s.err != nil {
		return session.Session{}, s.err
	}

	return s.session, nil
}

type protectedRecorder struct {
	calls  int
	userID uuid.UUID
	ok     bool
}

func (p *protectedRecorder) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.calls++
		p.userID, p.ok = userIDFromContext(r.Context())

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("protected"))
	})
}

func assertMiddlewareJSONError(t *testing.T, response *httptest.ResponseRecorder, wantStatus int, wantMessage string) {
	t.Helper()

	if response.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, wantStatus, response.Body.String())
	}

	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
	}

	if len(payload) != 1 || payload["error"] != wantMessage {
		t.Errorf("response body = %v, want one error field %q", payload, wantMessage)
	}
}

func newMiddlewareTestRequest(method, target, header string) *http.Request {
	request := httptest.NewRequest(method, target, nil)
	if header != "" {
		request.Header.Set("Authorization", header)
	}
	return request
}

func TestParseBearerToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		header string
		want   string
		wantOK bool
	}{
		{name: "standard", header: "Bearer token123", want: "token123", wantOK: true},
		{name: "lowercase scheme", header: "bearer token123", want: "token123", wantOK: true},
		{name: "mixed case scheme", header: "BeArEr token123", want: "token123", wantOK: true},
		{name: "empty", header: "", wantOK: false},
		{name: "scheme only", header: "Bearer", wantOK: false},
		{name: "empty token", header: "Bearer ", wantOK: false},
		{name: "double space", header: "Bearer  token123", wantOK: false},
		{name: "token with inner space", header: "Bearer a b", wantOK: false},
		{name: "token with tab", header: "Bearer a\tb", wantOK: false},
		{name: "wrong scheme", header: "Basic abc", wantOK: false},
		{name: "token scheme", header: "Token abc", wantOK: false},
		{name: "leading space", header: " Bearer token123", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, ok := parseBearerToken(tc.header)
			if ok != tc.wantOK || got != tc.want {
				t.Errorf("parseBearerToken(%q) = (%q, %v), want (%q, %v)", tc.header, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestAuthMiddlewareAcceptsValidToken(t *testing.T) {
	t.Parallel()

	const testToken = "middleware-valid-token-value-1234567890"

	for _, header := range []string{"Bearer " + testToken, "bearer " + testToken} {
		header := header
		t.Run(header[:6], func(t *testing.T) {
			t.Parallel()

			userID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
			lookup := &stubSessionLookup{session: session.Session{
				UserID:    userID,
				TokenHash: auth.HashToken(testToken),
				ExpiresAt: fixedLoginNow.Add(time.Hour),
				CreatedAt: fixedLoginNow,
			}}
			recorder := &protectedRecorder{}
			var logs bytes.Buffer

			handler := requireAuth(lookup, func() time.Time { return fixedLoginNow }, newTestLogger(slog.LevelInfo, &logs), recorder.handler())
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, newMiddlewareTestRequest(http.MethodGet, "/protected", header))

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
			}
			if response.Body.String() != "protected" {
				t.Errorf("body = %q, want protected handler response", response.Body.String())
			}
			if recorder.calls != 1 {
				t.Fatalf("protected handler calls = %d, want 1", recorder.calls)
			}
			if !recorder.ok || recorder.userID != userID {
				t.Errorf("handler user ID = (%v, %v), want (%v, true)", recorder.userID, recorder.ok, userID)
			}
			if len(lookup.calls) != 1 || lookup.calls[0] != auth.HashToken(testToken) {
				t.Errorf("lookup calls = %q, want exactly [%q]", lookup.calls, auth.HashToken(testToken))
			}
			if strings.Contains(logs.String(), testToken) || strings.Contains(logs.String(), auth.HashToken(testToken)) {
				t.Errorf("logs leak token or token hash: %s", logs.String())
			}
		})
	}
}

func TestAuthMiddlewareRejectsMissingOrMalformedAuthorization(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		headers []string
	}{
		{name: "no header", headers: nil},
		{name: "empty header", headers: []string{""}},
		{name: "scheme only", headers: []string{"Bearer"}},
		{name: "empty token", headers: []string{"Bearer "}},
		{name: "double space", headers: []string{"Bearer  token"}},
		{name: "token with inner space", headers: []string{"Bearer a b"}},
		{name: "basic scheme", headers: []string{"Basic abc"}},
		{name: "token scheme", headers: []string{"Token abc"}},
		{name: "two authorization headers", headers: []string{"Bearer token-one", "Bearer token-two"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			lookup := &stubSessionLookup{}
			recorder := &protectedRecorder{}
			var logs bytes.Buffer

			handler := requireAuth(lookup, func() time.Time { return fixedLoginNow }, newTestLogger(slog.LevelInfo, &logs), recorder.handler())
			request := httptest.NewRequest(http.MethodGet, "/protected", nil)
			for _, header := range tc.headers {
				request.Header.Add("Authorization", header)
			}
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			assertMiddlewareJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			if len(lookup.calls) != 0 {
				t.Errorf("lookup calls = %q, want none", lookup.calls)
			}
			if recorder.calls != 0 {
				t.Errorf("protected handler calls = %d, want none", recorder.calls)
			}
			assertNoSecretLeaks(t, logs.String(), "token", "Bearer")
		})
	}
}

func TestAuthMiddlewareRejectsExpiredToken(t *testing.T) {
	t.Parallel()

	const testToken = "middleware-expired-token-value-123456"

	tests := []struct {
		name      string
		expiresAt time.Time
		wantAllow bool
	}{
		{name: "expires exactly now", expiresAt: fixedLoginNow, wantAllow: false},
		{name: "expired before now", expiresAt: fixedLoginNow.Add(-time.Minute), wantAllow: false},
		{name: "expires after now", expiresAt: fixedLoginNow.Add(time.Nanosecond), wantAllow: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			userID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
			lookup := &stubSessionLookup{session: session.Session{
				UserID:    userID,
				TokenHash: auth.HashToken(testToken),
				ExpiresAt: tc.expiresAt,
				CreatedAt: fixedLoginNow,
			}}
			recorder := &protectedRecorder{}
			var logs bytes.Buffer

			handler := requireAuth(lookup, func() time.Time { return fixedLoginNow }, newTestLogger(slog.LevelInfo, &logs), recorder.handler())
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, newMiddlewareTestRequest(http.MethodGet, "/protected", "Bearer "+testToken))

			if len(lookup.calls) != 1 || lookup.calls[0] != auth.HashToken(testToken) {
				t.Errorf("lookup calls = %q, want one hash lookup", lookup.calls)
			}

			if tc.wantAllow {
				if response.Code != http.StatusOK {
					t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
				}
				if recorder.calls != 1 || !recorder.ok || recorder.userID != userID {
					t.Errorf("protected handler = (calls=%d, id=%v, ok=%v), want one call with %v", recorder.calls, recorder.userID, recorder.ok, userID)
				}
				return
			}

			assertMiddlewareJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			if recorder.calls != 0 {
				t.Errorf("protected handler calls = %d, want none", recorder.calls)
			}
			assertNoSecretLeaks(t, logs.String(), testToken, auth.HashToken(testToken))
		})
	}
}

func TestAuthMiddlewareRejectsUnknownToken(t *testing.T) {
	t.Parallel()

	const testToken = "middleware-unknown-token-value-123456"

	lookup := &stubSessionLookup{err: fmt.Errorf("get session by token hash: %w: %w", session.ErrNotFound, pgx.ErrNoRows)}
	recorder := &protectedRecorder{}
	var logs bytes.Buffer

	handler := requireAuth(lookup, func() time.Time { return fixedLoginNow }, newTestLogger(slog.LevelInfo, &logs), recorder.handler())
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, newMiddlewareTestRequest(http.MethodGet, "/protected", "Bearer "+testToken))

	assertMiddlewareJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	if recorder.calls != 0 {
		t.Errorf("protected handler calls = %d, want none", recorder.calls)
	}
	if len(lookup.calls) != 1 || lookup.calls[0] != auth.HashToken(testToken) {
		t.Errorf("lookup calls = %q, want one hash lookup", lookup.calls)
	}
	records := decodeLogRecords(t, &logs)
	if failed := messageRecords(records, "authentication failed"); len(failed) != 0 {
		t.Errorf("authentication failed log records = %d, want none; logs = %s", len(failed), logs.String())
	}
	assertNoSecretLeaks(t, logs.String(), testToken, auth.HashToken(testToken))
}

func TestAuthMiddlewareHandlesLookupError(t *testing.T) {
	t.Parallel()

	const testToken = "middleware-error-token-value-123456"

	lookupErr := errors.New("lookup db marker")
	deadlineErr := fmt.Errorf("lookup: %w", context.DeadlineExceeded)

	tests := []struct {
		name string
		err  error
	}{
		{name: "generic error", err: lookupErr},
		{name: "deadline error", err: deadlineErr},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			lookup := &stubSessionLookup{err: tc.err}
			recorder := &protectedRecorder{}
			var logs bytes.Buffer

			handler := requireAuth(lookup, func() time.Time { return fixedLoginNow }, newTestLogger(slog.LevelInfo, &logs), recorder.handler())
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, newMiddlewareTestRequest(http.MethodGet, "/protected", "Bearer "+testToken))

			assertMiddlewareJSONError(t, response, http.StatusInternalServerError, "internal server error")
			assertNoSecretLeaks(t, response.Body.String(),
				"marker", "closed pool", "deadline", testToken, auth.HashToken(testToken))
			if recorder.calls != 0 {
				t.Errorf("protected handler calls = %d, want none", recorder.calls)
			}

			records := decodeLogRecords(t, &logs)
			failed := messageRecords(records, "authentication failed")
			if len(failed) != 1 {
				t.Fatalf("authentication failed log records = %d, want 1; logs = %s", len(failed), logs.String())
			}
			if failed[0]["level"] != "ERROR" {
				t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
			}
			if failed[0]["error"] != tc.err.Error() {
				t.Errorf("error log error = %v, want %q", failed[0]["error"], tc.err.Error())
			}
			assertNoSecretLeaks(t, logs.String(), testToken, auth.HashToken(testToken))
		})
	}
}

func TestAuthMiddlewareRejectsNilUserID(t *testing.T) {
	t.Parallel()

	const testToken = "middleware-nil-user-token-value-123456"

	lookup := &stubSessionLookup{session: session.Session{
		UserID:    uuid.Nil,
		TokenHash: auth.HashToken(testToken),
		ExpiresAt: fixedLoginNow.Add(time.Hour),
		CreatedAt: fixedLoginNow,
	}}
	recorder := &protectedRecorder{}
	var logs bytes.Buffer

	handler := requireAuth(lookup, func() time.Time { return fixedLoginNow }, newTestLogger(slog.LevelInfo, &logs), recorder.handler())
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, newMiddlewareTestRequest(http.MethodGet, "/protected", "Bearer "+testToken))

	assertMiddlewareJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	if recorder.calls != 0 {
		t.Errorf("protected handler calls = %d, want none", recorder.calls)
	}
}

func TestUserIDFromContextAbsent(t *testing.T) {
	t.Parallel()

	if id, ok := userIDFromContext(context.Background()); ok || id != uuid.Nil {
		t.Errorf("userIDFromContext(Background) = (%v, %v), want (nil, false)", id, ok)
	}

	nilCtx := context.WithValue(context.Background(), userIDContextKey{}, uuid.Nil)
	if id, ok := userIDFromContext(nilCtx); ok || id != uuid.Nil {
		t.Errorf("userIDFromContext(nil id) = (%v, %v), want (nil, false)", id, ok)
	}

	wrongTypeCtx := context.WithValue(context.Background(), userIDContextKey{}, "not-a-uuid")
	if id, ok := userIDFromContext(wrongTypeCtx); ok || id != uuid.Nil {
		t.Errorf("userIDFromContext(wrong type) = (%v, %v), want (nil, false)", id, ok)
	}
}

func TestPublicRoutesDoNotRequireAuthorization(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	t.Run("health", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequest(http.MethodGet, healthPath, nil)
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
		}
	})

	t.Run("register", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newRegisterRequest(`{}`, "application/json"))

		if response.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusBadRequest, response.Body.String())
		}
	})

	t.Run("login", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newLoginRequest(`{}`, "application/json"))

		if response.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusBadRequest, response.Body.String())
		}
	})
}

func TestRateLimiterAllowAndWindow(t *testing.T) {
	t.Parallel()

	now := fixedLoginNow
	limiter := newRateLimiter(2, time.Minute, func() time.Time { return now })

	for i := 0; i < 2; i++ {
		allowed, retryAfter := limiter.allow("1.2.3.4")
		if !allowed || retryAfter != 0 {
			t.Fatalf("allow #%d = (%v, %v), want (true, 0)", i+1, allowed, retryAfter)
		}
	}

	allowed, retryAfter := limiter.allow("1.2.3.4")
	if allowed || retryAfter != time.Minute {
		t.Fatalf("third allow = (%v, %v), want (false, %v)", allowed, retryAfter, time.Minute)
	}

	now = now.Add(59 * time.Second)
	allowed, retryAfter = limiter.allow("1.2.3.4")
	if allowed || retryAfter != time.Second {
		t.Fatalf("allow after 59s = (%v, %v), want (false, %v)", allowed, retryAfter, time.Second)
	}

	now = now.Add(time.Second)
	allowed, retryAfter = limiter.allow("1.2.3.4")
	if !allowed || retryAfter != 0 {
		t.Fatalf("allow after 60s = (%v, %v), want (true, 0)", allowed, retryAfter)
	}

	if allowed, _ := limiter.allow("5.6.7.8"); !allowed {
		t.Error("allow(other key) = false, want true")
	}
}

func TestRateLimiterPurgesExpiredEntries(t *testing.T) {
	t.Parallel()

	now := fixedLoginNow
	limiter := newRateLimiter(1, time.Minute, func() time.Time { return now })

	for i := 0; i < rateLimitMaxEntries; i++ {
		key := fmt.Sprintf("10.0.%d.%d", i/256, i%256)
		if allowed, _ := limiter.allow(key); !allowed {
			t.Fatalf("allow(%q) = false, want true", key)
		}
	}

	now = now.Add(time.Minute)

	if allowed, _ := limiter.allow("new-key"); !allowed {
		t.Fatal("allow(new-key) after window = false, want true")
	}

	if len(limiter.entries) != 1 {
		t.Errorf("entries = %d, want 1 (expired entries purged)", len(limiter.entries))
	}

	now = now.Add(time.Minute)

	for i := 0; i < rateLimitMaxEntries; i++ {
		key := fmt.Sprintf("10.1.%d.%d", i/256, i%256)
		if allowed, _ := limiter.allow(key); !allowed {
			t.Fatalf("allow(%q) = false, want true", key)
		}
	}

	allowed, retryAfter := limiter.allow("overflow-key")
	if allowed || retryAfter != time.Minute {
		t.Fatalf("allow(overflow-key) = (%v, %v), want (false, %v)", allowed, retryAfter, time.Minute)
	}

	if len(limiter.entries) != rateLimitMaxEntries {
		t.Errorf("entries = %d, want %d", len(limiter.entries), rateLimitMaxEntries)
	}
}

func TestRateLimitMiddleware(t *testing.T) {
	t.Parallel()

	now := fixedLoginNow
	limiter := newRateLimiter(1, time.Minute, func() time.Time { return now })

	nextCalls := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nextCalls++
		w.WriteHeader(http.StatusNoContent)
	})

	handler := rateLimit(limiter, next)

	allowed := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	allowed.RemoteAddr = "1.2.3.4:1111"
	allowedResponse := httptest.NewRecorder()
	handler.ServeHTTP(allowedResponse, allowed)

	if allowedResponse.Code != http.StatusNoContent {
		t.Fatalf("allowed status = %d, want %d", allowedResponse.Code, http.StatusNoContent)
	}
	if nextCalls != 1 {
		t.Fatalf("next calls = %d, want 1", nextCalls)
	}

	denied := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	denied.RemoteAddr = "1.2.3.4:2222"
	deniedResponse := httptest.NewRecorder()
	handler.ServeHTTP(deniedResponse, denied)

	assertMiddlewareJSONError(t, deniedResponse, http.StatusTooManyRequests, "too many requests")
	if nextCalls != 1 {
		t.Errorf("next calls after denial = %d, want 1", nextCalls)
	}

	retryAfter := deniedResponse.Header().Get("Retry-After")
	if seconds, err := strconv.Atoi(retryAfter); err != nil || seconds != 60 {
		t.Errorf("Retry-After = %q, want 60", retryAfter)
	}
}

func TestClientIP(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		remoteAddr string
		want       string
	}{
		{name: "ipv4 with port", remoteAddr: "1.2.3.4:5678", want: "1.2.3.4"},
		{name: "ipv6 with port", remoteAddr: "[::1]:443", want: "::1"},
		{name: "no port", remoteAddr: "1.2.3.4", want: "1.2.3.4"},
		{name: "empty", remoteAddr: "", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequest(http.MethodPost, "/", nil)
			request.RemoteAddr = tc.remoteAddr

			if got := clientIP(request); got != tc.want {
				t.Errorf("clientIP(%q) = %q, want %q", tc.remoteAddr, got, tc.want)
			}
		})
	}
}

func TestTokenHashFromContextAbsent(t *testing.T) {
	t.Parallel()

	if hash, ok := tokenHashFromContext(context.Background()); ok || hash != "" {
		t.Errorf("tokenHashFromContext(Background) = (%q, %v), want (\"\", false)", hash, ok)
	}

	emptyCtx := context.WithValue(context.Background(), tokenHashContextKey{}, "")
	if hash, ok := tokenHashFromContext(emptyCtx); ok || hash != "" {
		t.Errorf("tokenHashFromContext(empty) = (%q, %v), want (\"\", false)", hash, ok)
	}

	wrongTypeCtx := context.WithValue(context.Background(), tokenHashContextKey{}, 42)
	if hash, ok := tokenHashFromContext(wrongTypeCtx); ok || hash != "" {
		t.Errorf("tokenHashFromContext(wrong type) = (%q, %v), want (\"\", false)", hash, ok)
	}
}

func TestAuthMiddlewareStoresTokenHash(t *testing.T) {
	t.Parallel()

	const testToken = "middleware-token-hash-value-1234567890"

	userID := uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
	lookup := &stubSessionLookup{session: session.Session{
		UserID:    userID,
		TokenHash: auth.HashToken(testToken),
		ExpiresAt: fixedLoginNow.Add(time.Hour),
		CreatedAt: fixedLoginNow,
	}}

	var (
		calls        int
		gotUserID    uuid.UUID
		gotUserOK    bool
		gotTokenHash string
		gotHashOK    bool
	)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotUserID, gotUserOK = userIDFromContext(r.Context())
		gotTokenHash, gotHashOK = tokenHashFromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	})

	handler := requireAuth(lookup, func() time.Time { return fixedLoginNow }, discardLogger(), next)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, newMiddlewareTestRequest(http.MethodPost, "/protected", "Bearer "+testToken))

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusNoContent, response.Body.String())
	}
	if calls != 1 {
		t.Fatalf("next calls = %d, want 1", calls)
	}
	if !gotUserOK || gotUserID != userID {
		t.Errorf("handler user ID = (%v, %v), want (%v, true)", gotUserID, gotUserOK, userID)
	}
	if !gotHashOK || gotTokenHash != auth.HashToken(testToken) {
		t.Errorf("handler token hash = (%q, %v), want (%q, true)", gotTokenHash, gotHashOK, auth.HashToken(testToken))
	}
	if gotTokenHash == testToken {
		t.Error("context token hash equals the plaintext token")
	}

	rejected := httptest.NewRecorder()
	handler.ServeHTTP(rejected, newMiddlewareTestRequest(http.MethodPost, "/protected", ""))

	if rejected.Code != http.StatusUnauthorized {
		t.Fatalf("rejected status = %d, want %d", rejected.Code, http.StatusUnauthorized)
	}
	if calls != 1 {
		t.Errorf("next calls after rejection = %d, want 1", calls)
	}
}
