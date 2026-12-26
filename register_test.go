package main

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
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"truscheck/internal/user"
)

const (
	testRegisterPassword   = "  Passw0rd with spaces  "
	testRegisterHash       = "$argon2id$v=19$m=65536,t=3,p=2$c3R1Yi1zYWx0$c3R1Yi1rZXk"
	testRegisterHashMarker = "c3R1Yi1zYWx0"
	testRegisterPassMarker = "Passw0rd"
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

type stubPasswordHasher struct {
	calls []string
	hash  string
	err   error
}

func (s *stubPasswordHasher) hashPassword(password string) (string, error) {
	s.calls = append(s.calls, password)

	if s.err != nil {
		return "", s.err
	}

	return s.hash, nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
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
		Email:     "alice@example.com",
		CreatedAt: time.Date(2026, 12, 26, 15, 4, 5, 123456789, time.UTC),
	}

	creator := &stubUserCreator{created: created}
	hasher := &stubPasswordHasher{hash: testRegisterHash}

	var logs bytes.Buffer

	handler := newRegisterHandler(creator, hasher.hashPassword, NewLogger(slog.LevelInfo, &logs))

	body := `{"username":"  Alice_1  ","email":"  Alice@Example.COM  ","password":"` + testRegisterPassword + `"}`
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

	wantKeys := map[string]bool{"id": true, "username": true, "email": true, "created_at": true}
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

	if payload["email"] != created.Email {
		t.Errorf("response email = %v, want %q", payload["email"], created.Email)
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

	if got := response.Body.String(); strings.Contains(got, testRegisterPassMarker) ||
		strings.Contains(got, testRegisterHash) || strings.Contains(got, "password") || strings.Contains(got, "hash") {
		t.Errorf("response body leaks secrets: %s", got)
	}

	if len(hasher.calls) != 1 || hasher.calls[0] != testRegisterPassword {
		t.Errorf("hasher calls = %q, want exactly [%q]", hasher.calls, testRegisterPassword)
	}

	if len(creator.calls) != 1 {
		t.Fatalf("creator calls = %d, want 1", len(creator.calls))
	}

	wantParams := user.CreateUserParams{
		Username:     "alice_1",
		Email:        "alice@example.com",
		PasswordHash: testRegisterHash,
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
	for _, marker := range []string{testRegisterPassMarker, testRegisterHashMarker, testRegisterHash, "alice", "example.com"} {
		if strings.Contains(gotLogs, marker) {
			t.Errorf("logs leak %q: %s", marker, gotLogs)
		}
	}
}

func TestRegisterHandlerRejectsInvalidRequests(t *testing.T) {
	t.Parallel()

	tooLongUsername := strings.Repeat("a", 33)
	tooLongEmail := strings.Repeat("a", 64) + "@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 62)
	if len(tooLongUsername) != 33 || len(tooLongEmail) != 255 {
		t.Fatalf("test fixtures have wrong lengths: username=%d email=%d", len(tooLongUsername), len(tooLongEmail))
	}

	tests := []struct {
		name string
		body string
	}{
		{name: "malformed json", body: `{"username":`},
		{name: "empty object", body: `{}`},
		{name: "unknown field", body: `{"username":"alice_1","email":"alice@example.com","password":"password123","extra":true}`},
		{name: "wrong password type", body: `{"username":"alice_1","email":"alice@example.com","password":12345678}`},
		{name: "null values", body: `{"username":null,"email":null,"password":null}`},
		{name: "missing username", body: `{"email":"alice@example.com","password":"password123"}`},
		{name: "missing email", body: `{"username":"alice_1","password":"password123"}`},
		{name: "missing password", body: `{"username":"alice_1","email":"alice@example.com"}`},
		{name: "empty fields", body: `{"username":"","email":"","password":""}`},
		{name: "username too short", body: `{"username":"ab","email":"alice@example.com","password":"password123"}`},
		{name: "username too long", body: `{"username":"` + tooLongUsername + `","email":"alice@example.com","password":"password123"}`},
		{name: "username illegal characters", body: `{"username":"al-ice","email":"alice@example.com","password":"password123"}`},
		{name: "email invalid syntax", body: `{"username":"alice_1","email":"not-an-email","password":"password123"}`},
		{name: "email too long", body: `{"username":"alice_1","email":"` + tooLongEmail + `","password":"password123"}`},
		{name: "password too short", body: `{"username":"alice_1","email":"alice@example.com","password":"1234567"}`},
		{name: "password too long", body: `{"username":"alice_1","email":"alice@example.com","password":"` + strings.Repeat("x", 129) + `"}`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			creator := &stubUserCreator{}
			hasher := &stubPasswordHasher{hash: testRegisterHash}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, hasher.hashPassword, NewLogger(slog.LevelInfo, &logs))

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

			if len(hasher.calls) != 0 {
				t.Errorf("hasher calls = %q, want none", hasher.calls)
			}

			if len(creator.calls) != 0 {
				t.Errorf("creator calls = %d, want none", len(creator.calls))
			}

			gotLogs := logs.String()
			for _, marker := range []string{"user registered", "password123", "alice", "example.com", testRegisterPassMarker} {
				if strings.Contains(gotLogs, marker) {
					t.Errorf("logs leak %q: %s", marker, gotLogs)
				}
			}
		})
	}
}

func TestRegisterRouteMethodAndNotFound(t *testing.T) {
	t.Parallel()

	handler := newHandler(nil, discardLogger())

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

const testRegisterValidBody = `{"username":"alice_1","email":"alice@example.com","password":"` + testRegisterPassword + `"}`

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
		Email:     "alice@example.com",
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
			hasher := &stubPasswordHasher{hash: testRegisterHash}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, hasher.hashPassword, NewLogger(slog.LevelInfo, &logs))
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

			if len(hasher.calls) != 0 {
				t.Errorf("hasher calls = %q, want none", hasher.calls)
			}

			if len(creator.calls) != 0 {
				t.Errorf("creator calls = %d, want none", len(creator.calls))
			}

			assertNoSecretLeaks(t, logs.String(), "user registered", testRegisterPassMarker, testRegisterHashMarker)
		})
	}
}

func TestRegisterHandlerBodyTooLarge(t *testing.T) {
	t.Parallel()

	bigBody := `{"username":"` + strings.Repeat("a", 20*1024) + `","email":"alice@example.com","password":"` + testRegisterPassword + `"}`
	if len(bigBody) <= 16<<10 {
		t.Fatalf("test fixture body length = %d, want > %d", len(bigBody), 16<<10)
	}

	creator := &stubUserCreator{}
	hasher := &stubPasswordHasher{hash: testRegisterHash}

	var logs bytes.Buffer

	handler := newRegisterHandler(creator, hasher.hashPassword, NewLogger(slog.LevelInfo, &logs))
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

	if len(hasher.calls) != 0 {
		t.Errorf("hasher calls = %q, want none", hasher.calls)
	}

	if len(creator.calls) != 0 {
		t.Errorf("creator calls = %d, want none", len(creator.calls))
	}

	assertNoSecretLeaks(t, response.Body.String(), testRegisterPassMarker, testRegisterHashMarker, "alice", "aaaa")
	assertNoSecretLeaks(t, logs.String(), "user registered", testRegisterPassMarker, testRegisterHashMarker, "alice", "aaaa")
}

func TestRegisterHandlerTrailingJSON(t *testing.T) {
	t.Parallel()

	created := user.User{
		ID:        uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60"),
		Username:  "alice_1",
		Email:     "alice@example.com",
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
			hasher := &stubPasswordHasher{hash: testRegisterHash}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, hasher.hashPassword, NewLogger(slog.LevelInfo, &logs))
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

			if len(hasher.calls) != 0 {
				t.Errorf("hasher calls = %q, want none", hasher.calls)
			}

			if len(creator.calls) != 0 {
				t.Errorf("creator calls = %d, want none", len(creator.calls))
			}

			assertNoSecretLeaks(t, logs.String(), "user registered", testRegisterPassMarker, testRegisterHashMarker)
		})
	}
}

func TestRegisterHandlerConflict(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		constraintName string
	}{
		{name: "duplicate email", constraintName: "users_email_lower_key"},
		{name: "duplicate username", constraintName: "users_username_lower_key"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			creator := &stubUserCreator{err: fmt.Errorf("insert user: %w", &pgconn.PgError{
				Code:           "23505",
				ConstraintName: tc.constraintName,
			})}
			hasher := &stubPasswordHasher{hash: testRegisterHash}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, hasher.hashPassword, NewLogger(slog.LevelInfo, &logs))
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

			if len(payload) != 1 || payload["error"] != "username or email already exists" {
				t.Errorf("response body = %v, want {\"error\":\"username or email already exists\"}", payload)
			}

			assertNoSecretLeaks(t, response.Body.String(), tc.constraintName, "23505", "insert user", testRegisterPassMarker, testRegisterHashMarker)

			if len(hasher.calls) != 1 {
				t.Errorf("hasher calls = %d, want 1", len(hasher.calls))
			}

			if len(creator.calls) != 1 {
				t.Errorf("creator calls = %d, want 1", len(creator.calls))
			}

			assertNoSecretLeaks(t, logs.String(), "user registered", tc.constraintName, testRegisterPassMarker, testRegisterHashMarker)
		})
	}
}

func TestRegisterHandlerCreatorValidationError(t *testing.T) {
	t.Parallel()

	creator := &stubUserCreator{err: fmt.Errorf("insert user: %w", user.ErrInvalidUsername)}
	hasher := &stubPasswordHasher{hash: testRegisterHash}

	var logs bytes.Buffer

	handler := newRegisterHandler(creator, hasher.hashPassword, NewLogger(slog.LevelInfo, &logs))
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

	assertNoSecretLeaks(t, logs.String(), "user registered", testRegisterPassMarker, testRegisterHashMarker)
}

func TestRegisterHandlerInternalErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		hasherErr        error
		creatorErr       error
		wantCreatorCalls int
	}{
		{
			name:             "hasher failure",
			hasherErr:        errors.New("hash password marker"),
			wantCreatorCalls: 0,
		},
		{
			name:             "creator failure",
			creatorErr:       errors.New("insert user: connection marker"),
			wantCreatorCalls: 1,
		},
		{
			name:             "creator context deadline",
			creatorErr:       fmt.Errorf("insert user: %w", context.DeadlineExceeded),
			wantCreatorCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			creator := &stubUserCreator{err: tc.creatorErr}
			hasher := &stubPasswordHasher{hash: testRegisterHash, err: tc.hasherErr}

			var logs bytes.Buffer

			handler := newRegisterHandler(creator, hasher.hashPassword, NewLogger(slog.LevelInfo, &logs))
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
				"marker", "closed pool", "127.0.0.1", "postgres", testRegisterPassMarker, testRegisterHashMarker, testRegisterHash)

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

			wantErr := tc.hasherErr
			if wantErr == nil {
				wantErr = tc.creatorErr
			}

			if failed[0]["error"] != wantErr.Error() {
				t.Errorf("error log error = %v, want %q", failed[0]["error"], wantErr.Error())
			}

			assertNoSecretLeaks(t, logs.String(),
				testRegisterPassMarker, testRegisterHashMarker, testRegisterHash, "alice", "example.com")
		})
	}
}
