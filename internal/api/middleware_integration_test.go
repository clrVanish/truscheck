package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/auth"
	"truscheck/internal/config"
	"truscheck/internal/db/dbtest"
	"truscheck/internal/session"
)

func loginIntegrationToken(t *testing.T, handler http.Handler, username, password string) string {
	t.Helper()

	body := `{"username":"` + username + `","password":"` + password + `"}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, newLoginRequest(body, "application/json"))

	if response.Code != http.StatusOK {
		t.Fatalf("login status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("login response is not valid JSON: %v; body = %s", err, response.Body.String())
	}

	token, ok := payload["access_token"].(string)
	if !ok || token == "" {
		t.Fatalf("login response access_token = %v, want non-empty string", payload["access_token"])
	}

	return token
}

func TestMiddlewareIntegrationLoginToken(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	logger := newTestLogger(slog.LevelInfo, &logs)
	handler := NewHandler(pool, config.DefaultCheckInCooldown, logger)

	const (
		rawPassword = "  MiddleP4ss  "
		passMark    = "MiddleP4ss"
	)
	userID := registerLoginTestUser(t, handler, "  Middle_User  ", rawPassword)
	token := loginIntegrationToken(t, handler, "  Middle_User  ", rawPassword)

	recorder := &protectedRecorder{}
	protected := requireAuth(session.NewRepository(pool), time.Now, logger, recorder.handler())

	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	protected.ServeHTTP(response, request)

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

	tokenHash := auth.HashToken(token)

	var hashRowCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE token_hash = $1", tokenHash).Scan(&hashRowCount); err != nil {
		t.Fatalf("count sessions by token hash: %v", err)
	}
	if hashRowCount != 1 {
		t.Errorf("sessions rows with token hash = %d, want 1", hashRowCount)
	}

	var plaintextRowCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE token_hash = $1", token).Scan(&plaintextRowCount); err != nil {
		t.Fatalf("count sessions by plaintext token: %v", err)
	}
	if plaintextRowCount != 0 {
		t.Errorf("sessions rows with plaintext token = %d, want 0", plaintextRowCount)
	}

	assertNoSecretLeaks(t, logs.String(), token, tokenHash, passMark, rawPassword, "middle_user", "Middle_User")
}

func TestMiddlewareIntegrationRejectsUnknownAndMalformed(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	logger := newTestLogger(slog.LevelInfo, &logs)

	unknownToken, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}

	recorder := &protectedRecorder{}
	protected := requireAuth(session.NewRepository(pool), time.Now, logger, recorder.handler())

	t.Run("unknown token", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/protected", nil)
		request.Header.Set("Authorization", "Bearer "+unknownToken)
		response := httptest.NewRecorder()

		protected.ServeHTTP(response, request)

		assertMiddlewareJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	malformedTests := []struct {
		name    string
		headers []string
	}{
		{name: "missing header", headers: nil},
		{name: "scheme only", headers: []string{"Bearer"}},
		{name: "basic scheme", headers: []string{"Basic " + unknownToken}},
	}

	for _, tc := range malformedTests {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/protected", nil)
			for _, header := range tc.headers {
				request.Header.Add("Authorization", header)
			}
			response := httptest.NewRecorder()

			protected.ServeHTTP(response, request)

			assertMiddlewareJSONError(t, response, http.StatusUnauthorized, "unauthorized")
		})
	}

	if recorder.calls != 0 {
		t.Errorf("protected handler calls = %d, want none", recorder.calls)
	}
	if got := dbtest.CountSessionsRows(t, ctx, db); got != 0 {
		t.Errorf("sessions row count = %d, want 0", got)
	}
	assertNoSecretLeaks(t, logs.String(), unknownToken, auth.HashToken(unknownToken))
}

func TestMiddlewareIntegrationRejectsExpired(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	logger := newTestLogger(slog.LevelInfo, &logs)
	handler := NewHandler(pool, config.DefaultCheckInCooldown, logger)

	const rawPassword = "  ExpiredP4ss  "
	userID := registerLoginTestUser(t, handler, "  Expired_User  ", rawPassword)

	repo := session.NewRepository(pool)
	token, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}

	if _, err := repo.Create(ctx, session.CreateSessionParams{
		UserID:    userID,
		TokenHash: auth.HashToken(token),
		ExpiresAt: time.Now().UTC().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("Create(expired session) error = %v", err)
	}

	recorder := &protectedRecorder{}
	protected := requireAuth(repo, time.Now, logger, recorder.handler())

	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	protected.ServeHTTP(response, request)

	assertMiddlewareJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	if recorder.calls != 0 {
		t.Errorf("protected handler calls = %d, want none", recorder.calls)
	}
	if got := dbtest.CountSessionsRows(t, ctx, db); got != 1 {
		t.Errorf("sessions row count = %d, want 1", got)
	}
	assertNoSecretLeaks(t, logs.String(), token, auth.HashToken(token), rawPassword)
}

func TestMiddlewareIntegrationIgnoresUntrustedUserID(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	_, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	logger := newTestLogger(slog.LevelInfo, &logs)
	handler := NewHandler(pool, config.DefaultCheckInCooldown, logger)

	const rawPassword = "  TrustedP4ss  "
	userID := registerLoginTestUser(t, handler, "  Trusted_User  ", rawPassword)
	token := loginIntegrationToken(t, handler, "  Trusted_User  ", rawPassword)
	otherID := uuid.New()

	recorder := &protectedRecorder{}
	protected := requireAuth(session.NewRepository(pool), time.Now, logger, recorder.handler())

	request := httptest.NewRequest(http.MethodPost, "/protected?user_id="+otherID.String(), strings.NewReader(`{"user_id":"`+otherID.String()+`"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-User-ID", otherID.String())
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	protected.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
	}
	if recorder.calls != 1 {
		t.Fatalf("protected handler calls = %d, want 1", recorder.calls)
	}
	if !recorder.ok || recorder.userID != userID {
		t.Errorf("handler user ID = (%v, %v), want trusted %v from context", recorder.userID, recorder.ok, userID)
	}
	if recorder.userID == otherID {
		t.Errorf("handler user ID = untrusted %v from request body/query/header", otherID)
	}
}

func TestMiddlewareIntegrationDatabaseFailure(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	_, pool := dbtest.NewRepositoryEnv(t, dbtest.Context(t), cfg)

	var logs bytes.Buffer
	logger := newTestLogger(slog.LevelInfo, &logs)

	pool.Close()

	token, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}

	recorder := &protectedRecorder{}
	protected := requireAuth(session.NewRepository(pool), time.Now, logger, recorder.handler())

	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	protected.ServeHTTP(response, request)

	assertMiddlewareJSONError(t, response, http.StatusInternalServerError, "internal server error")
	assertNoSecretLeaks(t, response.Body.String(),
		"closed pool", cfg.Host, cfg.Name, token, auth.HashToken(token), "lookup")
	if recorder.calls != 0 {
		t.Errorf("protected handler calls = %d, want none", recorder.calls)
	}

	records := decodeLogRecords(t, &logs)
	failed := messageRecords(records, "authentication failed")
	if len(failed) != 1 {
		t.Fatalf("authentication failed log records = %d, want 1; logs = %s", len(failed), logs.String())
	}
	assertNoSecretLeaks(t, logs.String(), token, auth.HashToken(token))
}
