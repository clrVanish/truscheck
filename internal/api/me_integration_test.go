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

	"github.com/jackc/pgx/v5/pgxpool"

	"truscheck/internal/auth"
	"truscheck/internal/config"
	"truscheck/internal/db/dbtest"
	"truscheck/internal/session"
	"truscheck/internal/user"
)

func newMeIntegrationRequest(method, target, token string) *http.Request {
	request := httptest.NewRequest(method, target, nil)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return request
}

func TestMeIntegrationReturnsCurrentUser(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, config.DefaultCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const (
		usernameInput = "  Me_Profile_User  "
		rawPassword   = "  MeProfileP4ss  "
		passwordMark  = "MeProfileP4ss"
	)

	userID := registerLoginTestUser(t, handler, usernameInput, rawPassword)
	token := loginIntegrationToken(t, handler, usernameInput, rawPassword)
	tokenHash := auth.HashToken(token)

	var (
		persistedUsername     string
		persistedCity         string
		persistedPasswordHash string
		persistedRecoveryHash string
		persistedCreatedAt    time.Time
	)
	err := db.QueryRowContext(ctx, `
		SELECT username, city, password_hash, recovery_code_hash, created_at
		FROM users
		WHERE id = $1::uuid
	`, userID.String()).Scan(
		&persistedUsername,
		&persistedCity,
		&persistedPasswordHash,
		&persistedRecoveryHash,
		&persistedCreatedAt,
	)
	if err != nil {
		t.Fatalf("query user row: %v", err)
	}
	persistedCreatedAt = persistedCreatedAt.UTC()

	if persistedUsername != "me_profile_user" {
		t.Fatalf("persisted username = %q, want %q", persistedUsername, "me_profile_user")
	}
	if persistedCity == "" {
		t.Fatal("persisted city is empty")
	}
	if persistedPasswordHash == "" || persistedRecoveryHash == "" {
		t.Fatal("persisted password/recovery hash is empty")
	}

	logLenBefore := logs.Len()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, newMeIntegrationRequest(http.MethodGet, mePath, token))

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
	}

	wantKeys := map[string]bool{"id": true, "username": true, "city": true, "created_at": true}
	if len(payload) != len(wantKeys) {
		t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
	}
	for key := range wantKeys {
		if _, ok := payload[key]; !ok {
			t.Errorf("response missing key %q; body = %s", key, response.Body.String())
		}
	}

	if payload["id"] != userID.String() {
		t.Errorf("response id = %v, want %q", payload["id"], userID.String())
	}
	if payload["username"] != persistedUsername {
		t.Errorf("response username = %v, want %q", payload["username"], persistedUsername)
	}
	if payload["city"] != persistedCity {
		t.Errorf("response city = %v, want %q", payload["city"], persistedCity)
	}

	rawCreatedAt, ok := payload["created_at"].(string)
	if !ok {
		t.Fatalf("response created_at = %v, want string", payload["created_at"])
	}
	createdAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
	if err != nil {
		t.Fatalf("response created_at %q is not RFC3339Nano: %v", rawCreatedAt, err)
	}
	if !createdAt.Equal(persistedCreatedAt) {
		t.Errorf("response created_at = %v, want %v", createdAt, persistedCreatedAt)
	}
	if createdAt.Location() != time.UTC || !strings.HasSuffix(rawCreatedAt, "Z") {
		t.Errorf("response created_at = %q, want UTC with Z suffix", rawCreatedAt)
	}

	if logs.Len() != logLenBefore {
		t.Errorf("read produced %d additional log bytes, want none; logs = %s", logs.Len()-logLenBefore, logs.String())
	}
	records := decodeLogRecords(t, &logs)
	if failed := messageRecords(records, "current user failed"); len(failed) != 0 {
		t.Errorf("current user failed log records = %d, want none; logs = %s", len(failed), logs.String())
	}

	assertNoSecretLeaks(t, response.Body.String(),
		persistedPasswordHash, persistedRecoveryHash,
		"password_hash", "recovery_code_hash",
		rawPassword, passwordMark,
		token, tokenHash,
		"user_id")
	assertNoSecretLeaks(t, logs.String(),
		token, tokenHash,
		rawPassword, passwordMark,
		persistedPasswordHash, persistedRecoveryHash,
		persistedUsername, persistedCity)

	logLenBeforeQuery := logs.Len()
	queryResponse := httptest.NewRecorder()
	handler.ServeHTTP(queryResponse, newMeIntegrationRequest(http.MethodGet, mePath+"?user_id="+testCurrentUserOtherID.String(), token))

	assertCheckInJSONError(t, queryResponse, http.StatusBadRequest, "invalid request")
	if logs.Len() != logLenBeforeQuery {
		t.Errorf("query rejection produced %d additional log bytes, want none; logs = %s", logs.Len()-logLenBeforeQuery, logs.String())
	}
	assertNoSecretLeaks(t, queryResponse.Body.String(),
		testCurrentUserOtherID.String(),
		token, tokenHash,
		rawPassword, passwordMark,
		persistedPasswordHash, persistedRecoveryHash,
		persistedUsername, persistedCity,
		"password_hash", "recovery_code_hash")

	logLenBeforeHistory := logs.Len()
	historyResponse := httptest.NewRecorder()
	handler.ServeHTTP(historyResponse, newMeIntegrationRequest(http.MethodGet, meCheckInsPath, token))

	if historyResponse.Code != http.StatusOK {
		t.Fatalf("history status = %d, want %d; body = %s", historyResponse.Code, http.StatusOK, historyResponse.Body.String())
	}
	if got := historyResponse.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("history Content-Type = %q, want application/json", got)
	}

	var historyPayload map[string]any
	if err := json.Unmarshal(historyResponse.Body.Bytes(), &historyPayload); err != nil {
		t.Fatalf("history response body is not valid JSON: %v; body = %s", err, historyResponse.Body.String())
	}
	if len(historyPayload) != 2 {
		t.Fatalf("history response keys = %v, want exactly items and next_cursor", historyPayload)
	}
	rawItems, ok := historyPayload["items"]
	if !ok {
		t.Fatalf("history response missing items; body = %s", historyResponse.Body.String())
	}
	items, ok := rawItems.([]any)
	if !ok || items == nil {
		t.Fatalf("history items = %v, want JSON array", rawItems)
	}
	if len(items) != 0 {
		t.Errorf("history items length = %d, want 0", len(items))
	}
	if value, present := historyPayload["next_cursor"]; !present || value != nil {
		t.Errorf("history next_cursor = %v (present %v), want null", value, present)
	}
	if !strings.Contains(historyResponse.Body.String(), `"items":[]`) {
		t.Errorf("history body = %s, want items rendered as []", historyResponse.Body.String())
	}

	if logs.Len() != logLenBeforeHistory {
		t.Errorf("history read produced %d additional log bytes, want none; logs = %s", logs.Len()-logLenBeforeHistory, logs.String())
	}
	assertNoSecretLeaks(t, historyResponse.Body.String(),
		testCurrentUserOtherID.String(),
		token, tokenHash,
		rawPassword, passwordMark,
		persistedPasswordHash, persistedRecoveryHash,
		persistedUsername, persistedCity,
		"password_hash", "recovery_code_hash")
}

func TestMeIntegrationRequiresValidSession(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, config.DefaultCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const (
		username     = "me_session_user"
		rawPassword  = "  MeSessionP4ss  "
		passwordMark = "MeSessionP4ss"
	)

	userID := registerLoginTestUser(t, handler, username, rawPassword)

	expiredToken, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}
	if err := dbtest.InsertSessionRow(ctx, db, userID.String(), auth.HashToken(expiredToken), time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("insert expired session: %v", err)
	}

	unknownToken, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}

	logLenBeforeAuthFailures := logs.Len()

	missingResponse := httptest.NewRecorder()
	handler.ServeHTTP(missingResponse, newMeIntegrationRequest(http.MethodGet, mePath, ""))
	assertCheckInJSONError(t, missingResponse, http.StatusUnauthorized, "unauthorized")

	unknownResponse := httptest.NewRecorder()
	handler.ServeHTTP(unknownResponse, newMeIntegrationRequest(http.MethodGet, mePath, unknownToken))
	assertCheckInJSONError(t, unknownResponse, http.StatusUnauthorized, "unauthorized")

	expiredResponse := httptest.NewRecorder()
	handler.ServeHTTP(expiredResponse, newMeIntegrationRequest(http.MethodGet, mePath, expiredToken))
	assertCheckInJSONError(t, expiredResponse, http.StatusUnauthorized, "unauthorized")

	if logs.Len() != logLenBeforeAuthFailures {
		t.Errorf("auth failures produced %d additional log bytes, want none; logs = %s", logs.Len()-logLenBeforeAuthFailures, logs.String())
	}

	token := loginIntegrationToken(t, handler, username, rawPassword)
	tokenHash := auth.HashToken(token)

	logoutRequest := httptest.NewRequest(http.MethodPost, logoutPath, nil)
	logoutRequest.Header.Set("Authorization", "Bearer "+token)
	logoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(logoutResponse, logoutRequest)

	if logoutResponse.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want %d; body = %s", logoutResponse.Code, http.StatusNoContent, logoutResponse.Body.String())
	}
	if logoutResponse.Body.Len() != 0 {
		t.Errorf("logout body = %q, want empty", logoutResponse.Body.String())
	}

	var revokedTokenRows int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE token_hash = $1", tokenHash).Scan(&revokedTokenRows); err != nil {
		t.Fatalf("count sessions by revoked token hash: %v", err)
	}
	if revokedTokenRows != 0 {
		t.Errorf("sessions rows for revoked token = %d, want 0", revokedTokenRows)
	}

	logLenAfterLogout := logs.Len()
	revokedResponse := httptest.NewRecorder()
	handler.ServeHTTP(revokedResponse, newMeIntegrationRequest(http.MethodGet, mePath, token))
	assertCheckInJSONError(t, revokedResponse, http.StatusUnauthorized, "unauthorized")
	if logs.Len() != logLenAfterLogout {
		t.Errorf("revoked-token request produced %d additional log bytes, want none; logs = %s", logs.Len()-logLenAfterLogout, logs.String())
	}

	records := decodeLogRecords(t, &logs)
	if failed := messageRecords(records, "current user failed"); len(failed) != 0 {
		t.Errorf("current user failed log records = %d, want none; logs = %s", len(failed), logs.String())
	}
	if loggedOut := messageRecords(records, "user logged out"); len(loggedOut) != 1 {
		t.Errorf("user logged out log records = %d, want 1; logs = %s", len(loggedOut), logs.String())
	}

	for _, response := range []*httptest.ResponseRecorder{missingResponse, unknownResponse, expiredResponse, revokedResponse} {
		assertNoSecretLeaks(t, response.Body.String(),
			token, tokenHash,
			unknownToken, auth.HashToken(unknownToken),
			expiredToken, auth.HashToken(expiredToken),
			rawPassword, passwordMark,
			username, userID.String())
	}
	assertNoSecretLeaks(t, logs.String(),
		token, tokenHash,
		unknownToken, auth.HashToken(unknownToken),
		expiredToken, auth.HashToken(expiredToken),
		rawPassword, passwordMark,
		username, "password_hash", "recovery_code_hash")
}

func TestMeIntegrationDatabaseFailure(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	const (
		username     = "me_fail_user"
		rawPassword  = "  MeFailP4ss  "
		passwordMark = "MeFailP4ss"
	)

	setupHandler := NewHandler(pool, config.DefaultCheckInCooldown, discardLogger())
	userID := registerLoginTestUser(t, setupHandler, username, rawPassword)
	token := loginIntegrationToken(t, setupHandler, username, rawPassword)
	tokenHash := auth.HashToken(token)

	var (
		persistedUsername     string
		persistedCity         string
		persistedPasswordHash string
		persistedRecoveryHash string
		persistedCreatedAt    time.Time
	)
	if err := db.QueryRowContext(ctx, `
		SELECT username, city, password_hash, recovery_code_hash, created_at
		FROM users
		WHERE id = $1::uuid
	`, userID.String()).Scan(
		&persistedUsername,
		&persistedCity,
		&persistedPasswordHash,
		&persistedRecoveryHash,
		&persistedCreatedAt,
	); err != nil {
		t.Fatalf("query user row: %v", err)
	}
	persistedCreatedAt = persistedCreatedAt.UTC()

	var dbName string
	if err := db.QueryRowContext(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
		t.Fatalf("query current database: %v", err)
	}
	closedPool, err := pgxpool.New(ctx, dbtest.DSN(cfg, dbName))
	if err != nil {
		t.Fatalf("open second pgxpool: %v", err)
	}
	if err := closedPool.Ping(ctx); err != nil {
		closedPool.Close()
		t.Fatalf("ping second pgxpool: %v", err)
	}
	closedPool.Close()

	countBefore := dbtest.CountUsersRows(t, ctx, db)

	var logs bytes.Buffer
	logger := newTestLogger(slog.LevelInfo, &logs)
	protected := requireAuth(session.NewRepository(pool), time.Now, logger, newCurrentUserHandler(user.NewRepository(closedPool), logger))

	response := httptest.NewRecorder()
	protected.ServeHTTP(response, newMeIntegrationRequest(http.MethodGet, mePath, token))

	assertCheckInJSONError(t, response, http.StatusInternalServerError, "internal server error")
	assertNoSecretLeaks(t, response.Body.String(),
		"closed pool", cfg.Host, dbName,
		token, tokenHash,
		rawPassword, passwordMark,
		persistedUsername, persistedCity,
		persistedPasswordHash, persistedRecoveryHash,
		persistedCreatedAt.Format(time.RFC3339Nano),
		userID.String(),
		"password_hash", "recovery_code_hash")

	if got := dbtest.CountUsersRows(t, ctx, db); got != countBefore {
		t.Errorf("users row count = %d, want %d", got, countBefore)
	}

	records := decodeLogRecords(t, &logs)
	if len(records) != 1 {
		t.Fatalf("log records = %d, want 1; logs = %s", len(records), logs.String())
	}
	failed := messageRecords(records, "current user failed")
	if len(failed) != 1 {
		t.Fatalf("current user failed log records = %d, want 1; logs = %s", len(failed), logs.String())
	}
	if failed[0]["level"] != "ERROR" {
		t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
	}
	if errText, ok := failed[0]["error"].(string); !ok || strings.TrimSpace(errText) == "" {
		t.Errorf("error log error = %v, want non-empty string", failed[0]["error"])
	}
	assertNoSecretLeaks(t, logs.String(),
		token, tokenHash,
		rawPassword, passwordMark,
		persistedUsername, persistedCity,
		persistedPasswordHash, persistedRecoveryHash,
		persistedCreatedAt.Format(time.RFC3339Nano),
		userID.String(),
		"password_hash", "recovery_code_hash")
}
