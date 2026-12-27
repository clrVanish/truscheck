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
)

func registerLoginTestUser(t *testing.T, handler http.Handler, username, password string) uuid.UUID {
	t.Helper()

	body := `{"username":"` + username + `","password":"` + password + `"}`
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, newRegisterRequest(body, "application/json"))

	if response.Code != http.StatusCreated {
		t.Fatalf("registration status = %d, want %d; body = %s", response.Code, http.StatusCreated, response.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("registration response is not valid JSON: %v; body = %s", err, response.Body.String())
	}

	rawID, ok := payload["id"].(string)
	if !ok {
		t.Fatalf("registration response id = %v, want string", payload["id"])
	}

	id, err := uuid.Parse(rawID)
	if err != nil {
		t.Fatalf("registration response id %q is not a UUID: %v", rawID, err)
	}

	return id
}

func TestLoginIntegrationSuccess(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, config.DefaultCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const (
		rawPassword  = "  Integr4t10n Pass  "
		passwordMark = "Integr4t10n"
	)

	userID := registerLoginTestUser(t, handler, "  Integ_User  ", rawPassword)

	body := `{"username":"  Integ_User  ","password":"` + rawPassword + `"}`
	beforeLogin := time.Now().UTC()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, newLoginRequest(body, "application/json"))
	afterLogin := time.Now().UTC()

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

	wantKeys := []string{"access_token", "expires_at"}
	if len(payload) != len(wantKeys) {
		t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
	}
	for _, key := range wantKeys {
		if _, ok := payload[key]; !ok {
			t.Errorf("response missing key %q; body = %s", key, response.Body.String())
		}
	}

	token, ok := payload["access_token"].(string)
	if !ok {
		t.Fatalf("response access_token = %v, want string", payload["access_token"])
	}
	if len(token) != 43 {
		t.Errorf("access_token length = %d, want 43", len(token))
	}
	if token == rawPassword || token == strings.TrimSpace(rawPassword) {
		t.Errorf("access_token = %q, must differ from password", token)
	}

	rawExpiresAt, ok := payload["expires_at"].(string)
	if !ok {
		t.Fatalf("response expires_at = %v, want string", payload["expires_at"])
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, rawExpiresAt)
	if err != nil {
		t.Fatalf("response expires_at %q is not RFC3339Nano: %v", rawExpiresAt, err)
	}
	if expiresAt.Location() != time.UTC {
		t.Errorf("response expires_at location = %v, want UTC", expiresAt.Location())
	}
	minExpiresAt := beforeLogin.Add(accessTokenTTL)
	maxExpiresAt := afterLogin.Add(accessTokenTTL)
	if expiresAt.Before(minExpiresAt) || expiresAt.After(maxExpiresAt) {
		t.Errorf("response expires_at = %v, want within [%v, %v]", expiresAt, minExpiresAt, maxExpiresAt)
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

	var (
		persistedUserID    string
		persistedTokenHash string
		persistedExpiresAt time.Time
		persistedCreatedAt time.Time
	)
	err = db.QueryRowContext(ctx, `
		SELECT user_id::text, token_hash, expires_at, created_at
		FROM sessions
		WHERE token_hash = $1
	`, tokenHash).Scan(&persistedUserID, &persistedTokenHash, &persistedExpiresAt, &persistedCreatedAt)
	if err != nil {
		t.Fatalf("query persisted session: %v", err)
	}

	if persistedUserID != userID.String() {
		t.Errorf("persisted user_id = %q, want %q", persistedUserID, userID.String())
	}
	if persistedTokenHash != tokenHash {
		t.Errorf("persisted token_hash = %q, want %q", persistedTokenHash, tokenHash)
	}
	if persistedTokenHash == token {
		t.Errorf("persisted token_hash = plaintext token, want hash")
	}
	if !persistedExpiresAt.Equal(expiresAt.Truncate(time.Microsecond)) {
		t.Errorf("persisted expires_at = %v, want %v (microsecond truncation)", persistedExpiresAt, expiresAt.Truncate(time.Microsecond))
	}
	if persistedCreatedAt.IsZero() {
		t.Error("persisted created_at is zero")
	}

	if got := dbtest.CountSessionsRows(t, ctx, db); got != 1 {
		t.Errorf("sessions row count = %d, want 1", got)
	}

	assertNoSecretLeaks(t, response.Body.String(),
		passwordMark, rawPassword, tokenHash, "password", "hash", "password_hash", "integ_user", "Integ_User")
	if got := strings.Count(response.Body.String(), token); got != 1 {
		t.Errorf("response contains access token %d times, want exactly once", got)
	}

	records := decodeLogRecords(t, &logs)
	loggedIn := messageRecords(records, "user logged in")
	if len(loggedIn) != 1 {
		t.Fatalf("user logged in log records = %d, want 1; logs = %s", len(loggedIn), logs.String())
	}
	if loggedIn[0]["user_id"] != userID.String() {
		t.Errorf("log user_id = %v, want %q", loggedIn[0]["user_id"], userID.String())
	}
	rawLogExpiresAt, ok := loggedIn[0]["expires_at"].(string)
	if !ok {
		t.Fatalf("log expires_at = %v, want string", loggedIn[0]["expires_at"])
	}
	logExpiresAt, err := time.Parse(time.RFC3339Nano, rawLogExpiresAt)
	if err != nil {
		t.Fatalf("log expires_at %q is not RFC3339Nano: %v", rawLogExpiresAt, err)
	}
	if !logExpiresAt.Equal(expiresAt) {
		t.Errorf("log expires_at = %v, want %v", logExpiresAt, expiresAt)
	}

	assertNoSecretLeaks(t, logs.String(),
		passwordMark, rawPassword, token, tokenHash, "password", "hash", "password_hash",
		"integ_user", "Integ_User", "access_token")
}

func TestLoginIntegrationInvalidCredentials(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, config.DefaultCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const (
		rawPassword  = "  CredP4ssword  "
		passwordMark = "CredP4ssword"
	)
	registerLoginTestUser(t, handler, "integ_cred_user", rawPassword)

	wrongBody := `{"username":"integ_cred_user","password":"  WrongP4ssword  "}`
	wrongResponse := httptest.NewRecorder()
	handler.ServeHTTP(wrongResponse, newLoginRequest(wrongBody, "application/json"))

	unknownBody := `{"username":"unknown_user","password":"  OtherP4ssword  "}`
	unknownResponse := httptest.NewRecorder()
	handler.ServeHTTP(unknownResponse, newLoginRequest(unknownBody, "application/json"))

	if wrongResponse.Code != http.StatusUnauthorized || unknownResponse.Code != http.StatusUnauthorized {
		t.Fatalf("statuses = %d, %d, want both %d", wrongResponse.Code, unknownResponse.Code, http.StatusUnauthorized)
	}
	if wrongResponse.Body.String() != unknownResponse.Body.String() {
		t.Errorf("bodies differ: wrong password = %q, unknown username = %q", wrongResponse.Body.String(), unknownResponse.Body.String())
	}
	if strings.TrimSpace(wrongResponse.Body.String()) != `{"error":"invalid credentials"}` {
		t.Errorf("body = %q, want neutral invalid credentials error", wrongResponse.Body.String())
	}

	invalidBody := `{"username":"ab","password":"  OtherP4ssword  "}`
	invalidResponse := httptest.NewRecorder()
	handler.ServeHTTP(invalidResponse, newLoginRequest(invalidBody, "application/json"))

	if invalidResponse.Code != http.StatusBadRequest {
		t.Fatalf("invalid format status = %d, want %d; body = %s", invalidResponse.Code, http.StatusBadRequest, invalidResponse.Body.String())
	}
	if strings.TrimSpace(invalidResponse.Body.String()) != `{"error":"invalid request"}` {
		t.Errorf("body = %q, want invalid request error", invalidResponse.Body.String())
	}

	if got := dbtest.CountSessionsRows(t, ctx, db); got != 0 {
		t.Errorf("sessions row count = %d, want 0", got)
	}

	assertNoSecretLeaks(t, wrongResponse.Body.String(),
		passwordMark, rawPassword, "WrongP4ssword", "integ_cred_user", "password_hash")
	assertNoSecretLeaks(t, unknownResponse.Body.String(),
		passwordMark, rawPassword, "OtherP4ssword", "unknown_user", "password_hash")

	records := decodeLogRecords(t, &logs)
	if loggedIn := messageRecords(records, "user logged in"); len(loggedIn) != 0 {
		t.Errorf("user logged in log records = %d, want none; logs = %s", len(loggedIn), logs.String())
	}
	assertNoSecretLeaks(t, logs.String(),
		passwordMark, rawPassword, "WrongP4ssword", "OtherP4ssword",
		"integ_cred_user", "unknown_user", "password_hash")
}

func TestLoginIntegrationDatabaseFailure(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, config.DefaultCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	pool.Close()

	const (
		passwordMark = "FailLoginP4ss"
		rawPassword  = "  " + passwordMark + "  "
	)
	body := `{"username":"fail_login_user","password":"` + rawPassword + `"}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, newLoginRequest(body, "application/json"))

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusInternalServerError, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
	}
	if len(payload) != 1 || payload["error"] != "internal server error" {
		t.Errorf("response body = %v, want {\"error\":\"internal server error\"}", payload)
	}

	assertNoSecretLeaks(t, response.Body.String(),
		"closed pool", cfg.Host, cfg.Name, passwordMark, rawPassword, "fail_login_user",
		"password_hash", "token_hash")

	if got := dbtest.CountSessionsRows(t, ctx, db); got != 0 {
		t.Errorf("sessions row count = %d, want 0", got)
	}

	records := decodeLogRecords(t, &logs)
	if loggedIn := messageRecords(records, "user logged in"); len(loggedIn) != 0 {
		t.Errorf("user logged in log records = %d, want none; logs = %s", len(loggedIn), logs.String())
	}
	if failed := messageRecords(records, "user login failed"); len(failed) != 1 {
		t.Fatalf("user login failed log records = %d, want 1; logs = %s", len(failed), logs.String())
	}

	assertNoSecretLeaks(t, logs.String(),
		passwordMark, rawPassword, "fail_login_user", "password_hash", "token_hash")
}
