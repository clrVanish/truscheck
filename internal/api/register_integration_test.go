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

	"truscheck/internal/config"
	"truscheck/internal/db/dbtest"
)

func TestRegisterIntegrationSuccess(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer

	handler := NewHandler(pool, config.DefaultCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const (
		rawPassword  = "  Integr4t10n Pass  "
		trimmedPass  = "Integr4t10n Pass"
		passwordMark = "Integr4t10n"
	)

	body := `{"username":"  Integ_User  ","password":"` + rawPassword + `"}`
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, newRegisterRequest(body, "application/json"))

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusCreated, response.Body.String())
	}

	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
	}

	wantKeys := []string{"id", "username", "city", "created_at", "recovery_code"}
	if len(payload) != len(wantKeys) {
		t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
	}

	for _, key := range wantKeys {
		if _, ok := payload[key]; !ok {
			t.Errorf("response missing key %q; body = %s", key, response.Body.String())
		}
	}

	rawID, ok := payload["id"].(string)
	if !ok {
		t.Fatalf("response id = %v, want string", payload["id"])
	}

	id, err := uuid.Parse(rawID)
	if err != nil {
		t.Fatalf("response id %q is not a UUID: %v", rawID, err)
	}

	if payload["username"] != "integ_user" {
		t.Errorf("response username = %v, want %q", payload["username"], "integ_user")
	}

	if payload["city"] != "Другой" {
		t.Errorf("response city = %v, want %q", payload["city"], "Другой")
	}

	recoveryCode, ok := payload["recovery_code"].(string)
	if !ok || recoveryCode == "" {
		t.Fatalf("response recovery_code = %v, want non-empty string", payload["recovery_code"])
	}

	rawCreatedAt, ok := payload["created_at"].(string)
	if !ok {
		t.Fatalf("response created_at = %v, want string", payload["created_at"])
	}

	responseCreatedAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
	if err != nil {
		t.Fatalf("response created_at %q is not RFC3339Nano: %v", rawCreatedAt, err)
	}

	var (
		persistedUsername     string
		persistedCity         string
		persistedPasswordHash string
		persistedRecoveryHash string
		persistedCreatedAt    time.Time
	)

	err = db.QueryRowContext(ctx, `
		SELECT username, city, password_hash, recovery_code_hash, created_at
		FROM users
		WHERE id = $1::uuid
	`, id.String()).Scan(&persistedUsername, &persistedCity, &persistedPasswordHash, &persistedRecoveryHash, &persistedCreatedAt)
	if err != nil {
		t.Fatalf("query persisted user: %v", err)
	}

	if persistedUsername != "integ_user" {
		t.Errorf("persisted username = %q, want %q", persistedUsername, "integ_user")
	}

	if persistedCity != "Другой" {
		t.Errorf("persisted city = %q, want %q", persistedCity, "Другой")
	}

	if !strings.HasPrefix(persistedPasswordHash, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Errorf("persisted password_hash = %q, want Argon2id PHC string", persistedPasswordHash)
	}

	if persistedPasswordHash == rawPassword || persistedPasswordHash == trimmedPass {
		t.Errorf("persisted password_hash = %q, must differ from raw and trimmed password", persistedPasswordHash)
	}

	if !strings.HasPrefix(persistedRecoveryHash, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Errorf("persisted recovery_code_hash = %q, want Argon2id PHC string", persistedRecoveryHash)
	}

	if persistedRecoveryHash == recoveryCode {
		t.Errorf("persisted recovery_code_hash = %q, must differ from plaintext recovery code", persistedRecoveryHash)
	}

	if !responseCreatedAt.Equal(persistedCreatedAt) {
		t.Errorf("response created_at = %v, want persisted %v", responseCreatedAt, persistedCreatedAt)
	}

	assertNoSecretLeaks(t, response.Body.String(),
		passwordMark, trimmedPass, rawPassword, persistedPasswordHash, persistedRecoveryHash,
		"password_hash", "password", "recovery_code_hash")

	if got := dbtest.CountUsersRows(t, ctx, db); got != 1 {
		t.Errorf("users row count = %d, want 1", got)
	}

	if !dbtest.TableExists(t, db, "users") {
		t.Error("users table missing after registration")
	}

	assertNoSecretLeaks(t, logs.String(),
		passwordMark, trimmedPass, rawPassword, persistedPasswordHash, recoveryCode, persistedRecoveryHash,
		"integ_user", "password_hash", "recovery_code_hash")

	records := decodeLogRecords(t, &logs)

	registered := messageRecords(records, "user registered")
	if len(registered) != 1 {
		t.Fatalf("user registered log records = %d, want 1; logs = %s", len(registered), logs.String())
	}

	if registered[0]["user_id"] != id.String() {
		t.Errorf("log user_id = %v, want %q", registered[0]["user_id"], id.String())
	}

	rawLogCreatedAt, ok := registered[0]["created_at"].(string)
	if !ok {
		t.Fatalf("log created_at = %v, want string", registered[0]["created_at"])
	}

	logCreatedAt, err := time.Parse(time.RFC3339Nano, rawLogCreatedAt)
	if err != nil {
		t.Fatalf("log created_at %q is not RFC3339Nano: %v", rawLogCreatedAt, err)
	}

	if !logCreatedAt.Equal(persistedCreatedAt) {
		t.Errorf("log created_at = %v, want persisted %v", logCreatedAt, persistedCreatedAt)
	}
}

func TestRegisterIntegrationConflict(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer

	handler := NewHandler(pool, config.DefaultCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	baseBody := `{"username":"Alice_01","password":"  BaseP4ssword  "}`
	baseResponse := httptest.NewRecorder()

	handler.ServeHTTP(baseResponse, newRegisterRequest(baseBody, "application/json"))

	if baseResponse.Code != http.StatusCreated {
		t.Fatalf("base registration status = %d, want %d; body = %s", baseResponse.Code, http.StatusCreated, baseResponse.Body.String())
	}

	tests := []struct {
		name        string
		body        string
		passwordKey string
	}{
		{
			name:        "duplicate username different case",
			body:        `{"username":"  alice_01  ","password":"  DupP4ssword2  "}`,
			passwordKey: "DupP4ssword2",
		},
	}

	var conflictBodies []string

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, newRegisterRequest(tc.body, "application/json"))

			if response.Code != http.StatusConflict {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusConflict, response.Body.String())
			}

			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}

			var payload map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
			}

			if len(payload) != 1 || payload["error"] != "username already exists" {
				t.Errorf("response body = %v, want {\"error\":\"username already exists\"}", payload)
			}

			assertNoSecretLeaks(t, response.Body.String(),
				"23505", "users_email_lower_key", "users_username_lower_key", "insert user",
				"recovery_code_hash", "recovery_code", tc.passwordKey)

			conflictBodies = append(conflictBodies, strings.TrimSpace(response.Body.String()))

			if got := dbtest.CountUsersRows(t, ctx, db); got != 1 {
				t.Errorf("users row count = %d, want 1", got)
			}
		})
	}

	if len(conflictBodies) != 1 || conflictBodies[0] != `{"error":"username already exists"}` {
		t.Errorf("conflict response bodies = %q, want one neutral body", conflictBodies)
	}

	assertNoSecretLeaks(t, logs.String(),
		"BaseP4ssword", "DupP4ssword2",
		"alice_01", "Alice_01", "recovery_code",
		"23505", "users_email_lower_key", "users_username_lower_key", "insert user")

	records := decodeLogRecords(t, &logs)

	if registered := messageRecords(records, "user registered"); len(registered) != 1 {
		t.Errorf("user registered log records = %d, want only the base registration; logs = %s", len(registered), logs.String())
	}
}

func TestRegisterIntegrationDatabaseFailure(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer

	handler := NewHandler(pool, config.DefaultCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	pool.Close()

	const passwordMarker = "FailP4ssword"

	body := `{"username":"fail_user","password":"  ` + passwordMarker + `  "}`
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, newRegisterRequest(body, "application/json"))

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
		"closed pool", cfg.Host, cfg.Name, passwordMarker, "fail_user",
		"password_hash", "recovery_code_hash", "recovery_code")

	records := decodeLogRecords(t, &logs)

	if registered := messageRecords(records, "user registered"); len(registered) != 0 {
		t.Errorf("user registered log records = %d, want none; logs = %s", len(registered), logs.String())
	}

	if failed := messageRecords(records, "user registration failed"); len(failed) != 1 {
		t.Fatalf("user registration failed log records = %d, want 1; logs = %s", len(failed), logs.String())
	}

	assertNoSecretLeaks(t, logs.String(), passwordMarker, "fail_user", "password_hash", "recovery_code_hash", "recovery_code")

	if got := dbtest.CountUsersRows(t, ctx, db); got != 0 {
		t.Errorf("users row count = %d, want 0", got)
	}
}
