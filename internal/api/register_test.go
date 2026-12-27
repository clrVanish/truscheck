package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"truscheck/internal/config"
	"truscheck/internal/user"
)

const (
	testRegisterPassword   = "  Passw0rd with spaces  "
	testRegisterHash       = "$argon2id$v=19$m=65536,t=3,p=2$c3R1Yi1zYWx0$c3R1Yi1rZXk"
	testRegisterHashMarker = "c3R1Yi1zYWx0"
	testRegisterPassMarker = "Passw0rd"
	testRecoveryCode       = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	testRecoveryCodeMarker = "JBSWY3DPEHPK3PXP"
	testRecoveryHash       = "$argon2id$v=19$m=65536,t=3,p=2$cmVjb3Zlcnktc2FsdA$cmVjb3Zlcnkta2V5"
	testRecoveryHashMarker = "cmVjb3Zlcnktc2FsdA"
	testRegisterCity       = "Другой"
)

type stubUserCreator struct {
	calls   []user.CreateUserParams
	created user.User
	err     error
}

func (s *stubUserCreator) Create(_ context.Context, params user.CreateUserParams) (user.User, error) {
	s.calls = append(s.calls, params)

	if s.err != nil {
		return user.User{}, s.err
	}

	return s.created, nil
}

type stubSecretHasher struct {
	calls []string
	hash  string
	err   error
}

func (s *stubSecretHasher) hashSecret(secret string) (string, error) {
	s.calls = append(s.calls, secret)

	if s.err != nil {
		return "", s.err
	}

	return s.hash, nil
}

type stubRecoveryCodeGenerator struct {
	calls int
	code  string
	err   error
}

func (s *stubRecoveryCodeGenerator) generate() (string, error) {
	s.calls++

	if s.err != nil {
		return "", s.err
	}

	return s.code, nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestLogger(level slog.Level, output io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(output, &slog.HandlerOptions{Level: level}))
}

func decodeLogRecords(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()

	var records []map[string]any

	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}

		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line %q is not valid JSON: %v", line, err)
		}

		records = append(records, record)
	}

	return records
}

func messageRecords(records []map[string]any, msg string) []map[string]any {
	var found []map[string]any

	for _, record := range records {
		if record["msg"] == msg {
			found = append(found, record)
		}
	}

	return found
}

func assertNoSecretLeaks(t *testing.T, text string, markers ...string) {
	t.Helper()

	for _, marker := range markers {
		if strings.Contains(text, marker) {
			t.Errorf("text leaks %q: %s", marker, text)
		}
	}
}

func TestRegisterHandlerSuccess(t *testing.T) {
	t.Parallel()

	created := user.User{
		ID:        uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60"),
		Username:  "alice_1",
		City:      testRegisterCity,
		CreatedAt: time.Date(2026, 12, 26, 15, 4, 5, 123456789, time.UTC),
	}

	creator := &stubUserCreator{created: created}
	generator := &stubRecoveryCodeGenerator{code: testRecoveryCode}
	passwordHasher := &stubSecretHasher{hash: testRegisterHash}
	recoveryHasher := &stubSecretHasher{hash: testRecoveryHash}

	var logs bytes.Buffer

	handler := newRegisterHandler(creator, generator.generate, passwordHasher.hashSecret, recoveryHasher.hashSecret, newTestLogger(slog.LevelInfo, &logs))

	body := `{"username":"  Alice_1  ","password":"` + testRegisterPassword + `"}`
	request := httptest.NewRequest(http.MethodPost, registerPath, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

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

	wantKeys := map[string]bool{
		"id":            true,
		"username":      true,
		"city":          true,
		"created_at":    true,
		"recovery_code": true,
	}
	if len(payload) != len(wantKeys) {
		t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
	}

	for key := range wantKeys {
		if _, ok := payload[key]; !ok {
			t.Errorf("response missing key %q; body = %s", key, response.Body.String())
		}
	}

	if payload["id"] != created.ID.String() {
		t.Errorf("response id = %v, want %q", payload["id"], created.ID.String())
	}

	if payload["username"] != created.Username {
		t.Errorf("response username = %v, want %q", payload["username"], created.Username)
	}

	if payload["city"] != testRegisterCity {
		t.Errorf("response city = %v, want %q", payload["city"], testRegisterCity)
	}

	if payload["recovery_code"] != testRecoveryCode {
		t.Errorf("response recovery_code = %v, want %q", payload["recovery_code"], testRecoveryCode)
	}

	rawCreatedAt, ok := payload["created_at"].(string)
	if !ok {
		t.Fatalf("response created_at = %v, want string", payload["created_at"])
	}

	parsedCreatedAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
	if err != nil {
		t.Fatalf("response created_at %q is not RFC3339Nano: %v", rawCreatedAt, err)
	}

	if !parsedCreatedAt.Equal(created.CreatedAt.UTC()) {
		t.Errorf("response created_at = %v, want %v", parsedCreatedAt, created.CreatedAt.UTC())
	}

	responseText := response.Body.String()
	assertNoSecretLeaks(t, responseText,
		testRegisterPassMarker, testRegisterHash, testRegisterHashMarker,
		testRecoveryHashMarker, "password", "hash", "password_hash", "recovery_code_hash")
	if got := strings.Count(responseText, testRecoveryCode); got != 1 {
		t.Errorf("response contains recovery code %d times, want exactly once; body = %s", got, responseText)
	}

	wantHashCalls := []string{testRecoveryCode}
	if len(recoveryHasher.calls) != 1 || recoveryHasher.calls[0] != wantHashCalls[0] {
		t.Errorf("recovery code hasher calls = %q, want exactly %q", recoveryHasher.calls, testRecoveryCode)
	}

	if generator.calls != 1 {
		t.Errorf("generator calls = %d, want 1", generator.calls)
	}

	if len(passwordHasher.calls) != 1 || passwordHasher.calls[0] != testRegisterPassword {
		t.Errorf("password hasher calls = %q, want exactly [%q]", passwordHasher.calls, testRegisterPassword)
	}

	if len(creator.calls) != 1 {
		t.Fatalf("creator calls = %d, want 1", len(creator.calls))
	}

	wantParams := user.CreateUserParams{
		Username:         "alice_1",
		PasswordHash:     testRegisterHash,
		RecoveryCodeHash: testRecoveryHash,
	}
	if creator.calls[0] != wantParams {
		t.Errorf("creator params = %+v, want %+v", creator.calls[0], wantParams)
	}

	records := decodeLogRecords(t, &logs)

	registered := messageRecords(records, "user registered")

	if len(registered) != 1 {
		t.Fatalf("user registered log records = %d, want 1; logs = %s", len(registered), logs.String())
	}

	if registered[0]["user_id"] != created.ID.String() {
		t.Errorf("log user_id = %v, want %q", registered[0]["user_id"], created.ID.String())
	}

	rawLogCreatedAt, ok := registered[0]["created_at"].(string)
	if !ok {
		t.Fatalf("log created_at = %v, want string", registered[0]["created_at"])
	}

	logCreatedAt, err := time.Parse(time.RFC3339Nano, rawLogCreatedAt)
	if err != nil {
		t.Fatalf("log created_at %q is not RFC3339Nano: %v", rawLogCreatedAt, err)
	}

	if !logCreatedAt.Equal(created.CreatedAt.UTC()) {
		t.Errorf("log created_at = %v, want %v", logCreatedAt, created.CreatedAt.UTC())
	}

	gotLogs := logs.String()
	assertNoSecretLeaks(t, gotLogs,
		testRegisterPassMarker, testRegisterHashMarker, testRegisterHash,
		testRecoveryCode, testRecoveryCodeMarker, testRecoveryHashMarker, testRecoveryHash,
		"alice", "password_hash", "recovery_code_hash")
}

func TestRegisterHandlerRejectsInvalidRequests(t *testing.T) {
	t.Parallel()

	tooLongUsername := strings.Repeat("a", 33)
	if len(tooLongUsername) != 33 {
		t.Fatalf("tooLongUsername length = %d, want 33", len(tooLongUsername))
	}

	tests := []struct {
		name string
		body string
	}{
		{name: "malformed json", body: `{"username":`},
		{name: "empty object", body: `{}`},
		{name: "unknown field", body: `{"username":"alice_1","password":"password123","extra":true}`},
		{name: "wrong password type", body: `{"username":"alice_1","password":12345678}`},
		{name: "null values", body: `{"username":null,"password":null}`},
		{name: "missing username", body: `{"password":"password123"}`},
		{name: "missing password", body: `{"username":"alice_1"}`},
		{name: "empty fields", body: `{"username":"","password":""}`},
		{name: "username too short", body: `{"username":"ab","password":"password123"}`},
		{name: "username too long", body: `{"username":"` + tooLongUsername + `","password":"password123"}`},
		{name: "username illegal characters", body: `{"username":"al-ice","password":"password123"}`},
		{name: "password too short", body: `{"username":"alice_1","password":"1234567"}`},
		{name: "password too long", body: `{"username":"alice_1","password":"` + strings.Repeat("x", 129) + `"}`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			creator := &stubUserCreator{}
			generator := &stubRecoveryCodeGenerator{code: testRecoveryCode}
			passwordHasher := &stubSecretHasher{hash: testRegisterHash}
			recoveryHasher := &stubSecretHasher{hash: testRecoveryHash}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, generator.generate, passwordHasher.hashSecret, recoveryHasher.hashSecret, newTestLogger(slog.LevelInfo, &logs))

			request := httptest.NewRequest(http.MethodPost, registerPath, strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusBadRequest, response.Body.String())
			}

			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}

			var payload map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
			}

			if len(payload) != 1 || payload["error"] != "invalid request" {
				t.Errorf("response body = %v, want {\"error\":\"invalid request\"}", payload)
			}

			if generator.calls != 0 {
				t.Errorf("generator calls = %d, want none", generator.calls)
			}

			if len(passwordHasher.calls) != 0 {
				t.Errorf("password hasher calls = %q, want none", passwordHasher.calls)
			}

			if len(recoveryHasher.calls) != 0 {
				t.Errorf("recovery code hasher calls = %q, want none", recoveryHasher.calls)
			}

			if len(creator.calls) != 0 {
				t.Errorf("creator calls = %d, want none", len(creator.calls))
			}

			gotLogs := logs.String()
			assertNoSecretLeaks(t, gotLogs, "user registered", "password123", "alice",
				testRegisterPassMarker, testRecoveryCode, testRecoveryHash)
		})
	}
}

func TestRegisterRouteMethodAndNotFound(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	t.Run("method not allowed", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequest(http.MethodGet, registerPath, nil)
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
		}

		if allow := response.Header().Get("Allow"); !strings.Contains(allow, http.MethodPost) {
			t.Errorf("Allow header = %q, want POST", allow)
		}
	})

	t.Run("unknown route", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/unknown", strings.NewReader(`{}`))
		response := httptest.NewRecorder()

		handler.ServeHTTP(response, request)

		if response.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
		}
	})
}

const testRegisterValidBody = `{"username":"alice_1","password":"` + testRegisterPassword + `"}`

func newRegisterRequest(body, contentType string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, registerPath, strings.NewReader(body))

	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	return request
}

func TestRegisterHandlerContentType(t *testing.T) {
	t.Parallel()

	created := user.User{
		ID:        uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60"),
		Username:  "alice_1",
		City:      testRegisterCity,
		CreatedAt: time.Date(2026, 12, 26, 15, 4, 5, 123456789, time.UTC),
	}

	tests := []struct {
		name        string
		contentType string
		wantStatus  int
	}{
		{name: "missing content type", contentType: "", wantStatus: http.StatusUnsupportedMediaType},
		{name: "plain text", contentType: "text/plain", wantStatus: http.StatusUnsupportedMediaType},
		{name: "json with charset parameter", contentType: "application/json; charset=utf-8", wantStatus: http.StatusCreated},
		{name: "json media type case insensitive", contentType: "Application/JSON", wantStatus: http.StatusCreated},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			creator := &stubUserCreator{created: created}
			generator := &stubRecoveryCodeGenerator{code: testRecoveryCode}
			passwordHasher := &stubSecretHasher{hash: testRegisterHash}
			recoveryHasher := &stubSecretHasher{hash: testRecoveryHash}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, generator.generate, passwordHasher.hashSecret, recoveryHasher.hashSecret, newTestLogger(slog.LevelInfo, &logs))
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, newRegisterRequest(testRegisterValidBody, tc.contentType))

			if response.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, tc.wantStatus, response.Body.String())
			}

			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}

			var payload map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
			}

			if tc.wantStatus != http.StatusUnsupportedMediaType {
				return
			}

			if len(payload) != 1 || payload["error"] != "unsupported media type" {
				t.Errorf("response body = %v, want {\"error\":\"unsupported media type\"}", payload)
			}

			if generator.calls != 0 {
				t.Errorf("generator calls = %d, want none", generator.calls)
			}

			if len(passwordHasher.calls) != 0 {
				t.Errorf("password hasher calls = %q, want none", passwordHasher.calls)
			}

			if len(recoveryHasher.calls) != 0 {
				t.Errorf("recovery code hasher calls = %q, want none", recoveryHasher.calls)
			}

			if len(creator.calls) != 0 {
				t.Errorf("creator calls = %d, want none", len(creator.calls))
			}

			assertNoSecretLeaks(t, logs.String(), "user registered", testRegisterPassMarker, testRegisterHashMarker, testRecoveryCode, testRecoveryHash)
		})
	}
}

func TestRegisterHandlerBodyTooLarge(t *testing.T) {
	t.Parallel()

	bigBody := `{"username":"` + strings.Repeat("a", 20*1024) + `","password":"` + testRegisterPassword + `"}`
	if len(bigBody) <= 16<<10 {
		t.Fatalf("test fixture body length = %d, want > %d", len(bigBody), 16<<10)
	}

	creator := &stubUserCreator{}
	generator := &stubRecoveryCodeGenerator{code: testRecoveryCode}
	passwordHasher := &stubSecretHasher{hash: testRegisterHash}
	recoveryHasher := &stubSecretHasher{hash: testRecoveryHash}

	var logs bytes.Buffer

	handler := newRegisterHandler(creator, generator.generate, passwordHasher.hashSecret, recoveryHasher.hashSecret, newTestLogger(slog.LevelInfo, &logs))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, newRegisterRequest(bigBody, "application/json"))

	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusRequestEntityTooLarge, response.Body.String())
	}

	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
	}

	if len(payload) != 1 || payload["error"] != "request body too large" {
		t.Errorf("response body = %v, want {\"error\":\"request body too large\"}", payload)
	}

	if generator.calls != 0 {
		t.Errorf("generator calls = %d, want none", generator.calls)
	}

	if len(passwordHasher.calls) != 0 {
		t.Errorf("password hasher calls = %q, want none", passwordHasher.calls)
	}

	if len(recoveryHasher.calls) != 0 {
		t.Errorf("recovery code hasher calls = %q, want none", recoveryHasher.calls)
	}

	if len(creator.calls) != 0 {
		t.Errorf("creator calls = %d, want none", len(creator.calls))
	}

	assertNoSecretLeaks(t, response.Body.String(), testRegisterPassMarker, testRegisterHashMarker, testRecoveryCode, testRecoveryHashMarker, "alice", "aaaa")
	assertNoSecretLeaks(t, logs.String(), "user registered", testRegisterPassMarker, testRegisterHashMarker, testRecoveryCode, testRecoveryHashMarker, "alice", "aaaa")
}

func TestRegisterHandlerTrailingJSON(t *testing.T) {
	t.Parallel()

	created := user.User{
		ID:        uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60"),
		Username:  "alice_1",
		City:      testRegisterCity,
		CreatedAt: time.Date(2026, 12, 26, 15, 4, 5, 123456789, time.UTC),
	}

	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "second object", body: testRegisterValidBody + `{}`, wantStatus: http.StatusBadRequest},
		{name: "trailing garbage", body: testRegisterValidBody + `garbage`, wantStatus: http.StatusBadRequest},
		{name: "trailing number", body: testRegisterValidBody + `123`, wantStatus: http.StatusBadRequest},
		{name: "trailing whitespace accepted", body: testRegisterValidBody + " \n\t", wantStatus: http.StatusCreated},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			creator := &stubUserCreator{created: created}
			generator := &stubRecoveryCodeGenerator{code: testRecoveryCode}
			passwordHasher := &stubSecretHasher{hash: testRegisterHash}
			recoveryHasher := &stubSecretHasher{hash: testRecoveryHash}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, generator.generate, passwordHasher.hashSecret, recoveryHasher.hashSecret, newTestLogger(slog.LevelInfo, &logs))
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, newRegisterRequest(tc.body, "application/json"))

			if response.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, tc.wantStatus, response.Body.String())
			}

			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}

			if tc.wantStatus != http.StatusBadRequest {
				return
			}

			var payload map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
			}

			if len(payload) != 1 || payload["error"] != "invalid request" {
				t.Errorf("response body = %v, want {\"error\":\"invalid request\"}", payload)
			}

			if generator.calls != 0 {
				t.Errorf("generator calls = %d, want none", generator.calls)
			}

			if len(passwordHasher.calls) != 0 {
				t.Errorf("password hasher calls = %q, want none", passwordHasher.calls)
			}

			if len(recoveryHasher.calls) != 0 {
				t.Errorf("recovery code hasher calls = %q, want none", recoveryHasher.calls)
			}

			if len(creator.calls) != 0 {
				t.Errorf("creator calls = %d, want none", len(creator.calls))
			}

			assertNoSecretLeaks(t, logs.String(), "user registered", testRegisterPassMarker, testRegisterHashMarker, testRecoveryCode, testRecoveryHash)
		})
	}
}

func TestRegisterHandlerConflict(t *testing.T) {
	t.Parallel()

	creator := &stubUserCreator{err: fmt.Errorf("insert user: %w", &pgconn.PgError{
		Code:           "23505",
		ConstraintName: "users_username_lower_key",
	})}
	generator := &stubRecoveryCodeGenerator{code: testRecoveryCode}
	passwordHasher := &stubSecretHasher{hash: testRegisterHash}
	recoveryHasher := &stubSecretHasher{hash: testRecoveryHash}

	var logs bytes.Buffer

	handler := newRegisterHandler(creator, generator.generate, passwordHasher.hashSecret, recoveryHasher.hashSecret, newTestLogger(slog.LevelInfo, &logs))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, newRegisterRequest(testRegisterValidBody, "application/json"))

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

	assertNoSecretLeaks(t, response.Body.String(), "users_username_lower_key", "23505", "insert user",
		testRegisterPassMarker, testRegisterHashMarker, testRegisterHash, testRecoveryCode, testRecoveryHashMarker, testRecoveryHash)

	if generator.calls != 1 {
		t.Errorf("generator calls = %d, want 1", generator.calls)
	}

	if len(passwordHasher.calls) != 1 {
		t.Errorf("password hasher calls = %d, want 1", len(passwordHasher.calls))
	}

	if len(recoveryHasher.calls) != 1 {
		t.Errorf("recovery code hasher calls = %d, want 1", len(recoveryHasher.calls))
	}

	if len(creator.calls) != 1 {
		t.Errorf("creator calls = %d, want 1", len(creator.calls))
	}

	assertNoSecretLeaks(t, logs.String(), "user registered", "users_username_lower_key", "23505", "insert user",
		testRegisterPassMarker, testRegisterHashMarker, testRegisterHash, testRecoveryCode, testRecoveryCodeMarker, testRecoveryHashMarker, testRecoveryHash)
}

func TestRegisterHandlerCreatorValidationError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		wantErr error
	}{
		{name: "invalid username", wantErr: user.ErrInvalidUsername},
		{name: "invalid password hash", wantErr: user.ErrInvalidPasswordHash},
		{name: "invalid recovery code hash", wantErr: user.ErrInvalidRecoveryCodeHash},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			creator := &stubUserCreator{err: fmt.Errorf("insert user: %w", tc.wantErr)}
			generator := &stubRecoveryCodeGenerator{code: testRecoveryCode}
			passwordHasher := &stubSecretHasher{hash: testRegisterHash}
			recoveryHasher := &stubSecretHasher{hash: testRecoveryHash}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, generator.generate, passwordHasher.hashSecret, recoveryHasher.hashSecret, newTestLogger(slog.LevelInfo, &logs))
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, newRegisterRequest(testRegisterValidBody, "application/json"))

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusBadRequest, response.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
			}

			if len(payload) != 1 || payload["error"] != "invalid request" {
				t.Errorf("response body = %v, want {\"error\":\"invalid request\"}", payload)
			}

			if len(creator.calls) != 1 {
				t.Errorf("creator calls = %d, want 1", len(creator.calls))
			}

			assertNoSecretLeaks(t, logs.String(), "user registered",
				testRegisterPassMarker, testRegisterHashMarker, testRegisterHash, testRecoveryCode, testRecoveryHashMarker, testRecoveryHash)
		})
	}
}

func TestRegisterHandlerInternalErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                   string
		generatorErr           error
		recoveryHasherErr      error
		passwordHasherErr      error
		creatorErr             error
		wantRecoveryHasherCall int
		wantPasswordHasherCall int
		wantCreatorCalls       int
	}{
		{
			name:                   "generator failure",
			generatorErr:           errors.New("generate recovery code marker"),
			wantRecoveryHasherCall: 0,
			wantPasswordHasherCall: 0,
			wantCreatorCalls:       0,
		},
		{
			name:                   "recovery code hasher failure",
			recoveryHasherErr:      errors.New("hash recovery code marker"),
			wantRecoveryHasherCall: 1,
			wantPasswordHasherCall: 0,
			wantCreatorCalls:       0,
		},
		{
			name:                   "password hasher failure",
			passwordHasherErr:      errors.New("hash password marker"),
			wantRecoveryHasherCall: 1,
			wantPasswordHasherCall: 1,
			wantCreatorCalls:       0,
		},
		{
			name:                   "creator failure",
			creatorErr:             errors.New("insert user: connection marker"),
			wantRecoveryHasherCall: 1,
			wantPasswordHasherCall: 1,
			wantCreatorCalls:       1,
		},
		{
			name:                   "creator context deadline",
			creatorErr:             fmt.Errorf("insert user: %w", context.DeadlineExceeded),
			wantRecoveryHasherCall: 1,
			wantPasswordHasherCall: 1,
			wantCreatorCalls:       1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			creator := &stubUserCreator{err: tc.creatorErr}
			generator := &stubRecoveryCodeGenerator{code: testRecoveryCode, err: tc.generatorErr}
			passwordHasher := &stubSecretHasher{hash: testRegisterHash, err: tc.passwordHasherErr}
			recoveryHasher := &stubSecretHasher{hash: testRecoveryHash, err: tc.recoveryHasherErr}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, generator.generate, passwordHasher.hashSecret, recoveryHasher.hashSecret, newTestLogger(slog.LevelInfo, &logs))
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, newRegisterRequest(testRegisterValidBody, "application/json"))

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
				"marker", "closed pool", "127.0.0.1", "postgres",
				testRegisterPassMarker, testRegisterHashMarker, testRegisterHash,
				testRecoveryCode, testRecoveryHashMarker, testRecoveryHash)

			if len(recoveryHasher.calls) != tc.wantRecoveryHasherCall {
				t.Errorf("recovery code hasher calls = %d, want %d", len(recoveryHasher.calls), tc.wantRecoveryHasherCall)
			}

			if len(passwordHasher.calls) != tc.wantPasswordHasherCall {
				t.Errorf("password hasher calls = %d, want %d", len(passwordHasher.calls), tc.wantPasswordHasherCall)
			}

			if len(creator.calls) != tc.wantCreatorCalls {
				t.Errorf("creator calls = %d, want %d", len(creator.calls), tc.wantCreatorCalls)
			}

			records := decodeLogRecords(t, &logs)

			if registered := messageRecords(records, "user registered"); len(registered) != 0 {
				t.Errorf("user registered log records = %d, want none; logs = %s", len(registered), logs.String())
			}

			failed := messageRecords(records, "user registration failed")
			if len(failed) != 1 {
				t.Fatalf("user registration failed log records = %d, want 1; logs = %s", len(failed), logs.String())
			}

			if failed[0]["level"] != "ERROR" {
				t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
			}

			wantErr := tc.generatorErr
			if wantErr == nil {
				wantErr = tc.recoveryHasherErr
			}
			if wantErr == nil {
				wantErr = tc.passwordHasherErr
			}
			if wantErr == nil {
				wantErr = tc.creatorErr
			}

			if failed[0]["error"] != wantErr.Error() {
				t.Errorf("error log error = %v, want %q", failed[0]["error"], wantErr.Error())
			}

			assertNoSecretLeaks(t, logs.String(),
				testRegisterPassMarker, testRegisterHashMarker, testRegisterHash,
				testRecoveryCode, testRecoveryCodeMarker, testRecoveryHashMarker, testRecoveryHash,
				"alice", "password_hash", "recovery_code_hash")
		})
	}
}

func TestRegisterRouteRateLimited(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	for i := 0; i < authRateLimitRequests; i++ {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newRegisterRequest(testRegisterValidBody, ""))

		if response.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("request #%d status = %d, want %d; body = %s", i+1, response.Code, http.StatusUnsupportedMediaType, response.Body.String())
		}
	}

	limited := httptest.NewRecorder()
	handler.ServeHTTP(limited, newRegisterRequest(testRegisterValidBody, "application/json"))

	assertMiddlewareJSONError(t, limited, http.StatusTooManyRequests, "too many requests")

	retryAfter := limited.Header().Get("Retry-After")
	if seconds, err := strconv.Atoi(retryAfter); err != nil || seconds < 1 {
		t.Errorf("Retry-After = %q, want positive integer seconds", retryAfter)
	}

	other := httptest.NewRecorder()
	handler.ServeHTTP(other, newLoginRequest(`{"username":"alice_1","password":"password-value"}`, ""))

	if other.Code != http.StatusUnsupportedMediaType {
		t.Errorf("login route status = %d, want %d (independent limiter)", other.Code, http.StatusUnsupportedMediaType)
	}
}
