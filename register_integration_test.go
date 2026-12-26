package main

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
)

func TestRegisterIntegrationSuccess(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	var logs bytes.Buffer

	handler := newHandler(pool, NewLogger(slog.LevelInfo, &logs))

	const (
		rawPassword  = "  Integr4t10n Pass  "
		trimmedPass  = "Integr4t10n Pass"
		passwordMark = "Integr4t10n"
	)

	body := `{"username":"  Integ_User  ","email":"  Integ@Example.COM  ","password":"` + rawPassword + `"}`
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

	wantKeys := []string{"id", "username", "email", "created_at"}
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

	if payload["email"] != "integ@example.com" {
		t.Errorf("response email = %v, want %q", payload["email"], "integ@example.com")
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
		persistedUsername  string
		persistedEmail     string
		persistedHash      string
		persistedCreatedAt time.Time
	)

	err = db.QueryRowContext(ctx, `
		SELECT username, email, password_hash, created_at
		FROM users
		WHERE id = $1::uuid
	`, id.String()).Scan(&persistedUsername, &persistedEmail, &persistedHash, &persistedCreatedAt)
	if err != nil {
		t.Fatalf("query persisted user: %v", err)
	}

	if persistedUsername != "integ_user" {
		t.Errorf("persisted username = %q, want %q", persistedUsername, "integ_user")
	}

	if persistedEmail != "integ@example.com" {
		t.Errorf("persisted email = %q, want %q", persistedEmail, "integ@example.com")
	}

	if !strings.HasPrefix(persistedHash, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Errorf("persisted password_hash = %q, want Argon2id PHC string", persistedHash)
	}

	if persistedHash == rawPassword || persistedHash == trimmedPass {
		t.Errorf("persisted password_hash = %q, must differ from raw and trimmed password", persistedHash)
	}

	if !responseCreatedAt.Equal(persistedCreatedAt) {
		t.Errorf("response created_at = %v, want persisted %v", responseCreatedAt, persistedCreatedAt)
	}

	assertNoSecretLeaks(t, response.Body.String(),
		passwordMark, trimmedPass, rawPassword, persistedHash, "password_hash", "password")

	if got := countUsersRows(t, ctx, db); got != 1 {
		t.Errorf("users row count = %d, want 1", got)
	}

	if !migrationTableExists(t, db, "users") {
		t.Error("users table missing after registration")
	}

	assertNoSecretLeaks(t, logs.String(),
		passwordMark, trimmedPass, rawPassword, persistedHash,
		"integ_user", "integ@example.com", "password_hash")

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
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	var logs bytes.Buffer

	handler := newHandler(pool, NewLogger(slog.LevelInfo, &logs))

	baseBody := `{"username":"Alice_01","email":"alice@example.com","password":"  BaseP4ssword  "}`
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
			name:        "duplicate email different case",
			body:        `{"username":"bob_01","email":"ALICE@EXAMPLE.COM","password":"  DupP4ssword1  "}`,
			passwordKey: "DupP4ssword1",
		},
		{
			name:        "duplicate username different case",
			body:        `{"username":"  alice_01  ","email":"bob@example.com","password":"  DupP4ssword2  "}`,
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

			if len(payload) != 1 || payload["error"] != "username or email already exists" {
				t.Errorf("response body = %v, want {\"error\":\"username or email already exists\"}", payload)
			}

			assertNoSecretLeaks(t, response.Body.String(),
				"23505", "users_email_lower_key", "users_username_lower_key", "insert user", tc.passwordKey)

			conflictBodies = append(conflictBodies, strings.TrimSpace(response.Body.String()))

			if got := countUsersRows(t, ctx, db); got != 1 {
				t.Errorf("users row count = %d, want 1", got)
			}
		})
	}

	if len(conflictBodies) != 2 || conflictBodies[0] != conflictBodies[1] {
		t.Errorf("conflict response bodies = %q, want identical neutral body", conflictBodies)
	}

	assertNoSecretLeaks(t, logs.String(),
		"BaseP4ssword", "DupP4ssword1", "DupP4ssword2",
		"alice@example.com", "bob@example.com", "alice_01", "Alice_01", "bob_01",
		"23505", "users_email_lower_key", "users_username_lower_key", "insert user")

	records := decodeLogRecords(t, &logs)

	if registered := messageRecords(records, "user registered"); len(registered) != 1 {
		t.Errorf("user registered log records = %d, want only the base registration; logs = %s", len(registered), logs.String())
	}
}

func TestRegisterIntegrationDatabaseFailure(t *testing.T) {
	cfg := requireMigrationTestConfig(t)
	t.Parallel()

	ctx := migrationTestContext(t)
	db, pool := newRepositoryTestEnv(t, ctx, cfg)

	var logs bytes.Buffer

	handler := newHandler(pool, NewLogger(slog.LevelInfo, &logs))

	pool.Close()

	const passwordMarker = "FailP4ssword"

	body := `{"username":"fail_user","email":"fail@example.com","password":"  ` + passwordMarker + `  "}`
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
		"closed pool", cfg.Host, cfg.Name, passwordMarker, "fail_user", "fail@example.com", "password_hash")

	records := decodeLogRecords(t, &logs)

	if registered := messageRecords(records, "user registered"); len(registered) != 0 {
		t.Errorf("user registered log records = %d, want none; logs = %s", len(registered), logs.String())
	}

	if failed := messageRecords(records, "user registration failed"); len(failed) != 1 {
		t.Fatalf("user registration failed log records = %d, want 1; logs = %s", len(failed), logs.String())
	}

	assertNoSecretLeaks(t, logs.String(), passwordMarker, "fail_user", "fail@example.com", "password_hash")

	if got := countUsersRows(t, ctx, db); got != 0 {
		t.Errorf("users row count = %d, want 0", got)
	}
}
