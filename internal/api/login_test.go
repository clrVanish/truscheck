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
	"truscheck/internal/user"
)

const (
	testLoginPassword           = "  Log1n Pass  "
	testLoginPassMarker         = "Log1n"
	testLoginPasswordHash       = "$argon2id$v=19$m=65536,t=3,p=2$c3R1Yi1zYWx0$c3R1Yi1rZXk"
	testLoginPasswordHashMarker = "c3R1Yi1zYWx0"
	testLoginToken              = "UNITtokenValue1234567890abcdefghijklmnopq"
	testLoginTokenMarker        = "UNITtokenValue"
	testLoginTokenHash          = "unittokenhashmarker0123456789abcdef0123456789abcdef01234567"
	testLoginTokenHashMarker    = "unittokenhashmarker"
)

var fixedLoginNow = time.Date(2026, 12, 26, 15, 4, 5, 123456789, time.UTC)

type stubUserByUsername struct {
	calls []string
	found user.User
	err   error
}

func (s *stubUserByUsername) GetByUsername(_ context.Context, username string) (user.User, error) {
	s.calls = append(s.calls, username)

	if s.err != nil {
		return user.User{}, s.err
	}

	return s.found, nil
}

type stubSessionCreator struct {
	calls []session.CreateSessionParams
	err   error
}

func (s *stubSessionCreator) Create(_ context.Context, params session.CreateSessionParams) (session.Session, error) {
	s.calls = append(s.calls, params)

	if s.err != nil {
		return session.Session{}, s.err
	}

	return session.Session{
		UserID:    params.UserID,
		TokenHash: params.TokenHash,
		ExpiresAt: params.ExpiresAt,
	}, nil
}

type stubTokenGenerator struct {
	calls int
	token string
	err   error
}

func (s *stubTokenGenerator) generate() (string, error) {
	s.calls++

	if s.err != nil {
		return "", s.err
	}

	return s.token, nil
}

type stubTokenHasher struct {
	calls []string
	hash  string
}

func (s *stubTokenHasher) hashToken(token string) string {
	s.calls = append(s.calls, token)

	return s.hash
}

type verifyCall struct {
	password string
	hash     string
}

type stubPasswordVerifier struct {
	calls   []verifyCall
	matched bool
	err     error
}

func (s *stubPasswordVerifier) verify(password, encodedHash string) (bool, error) {
	s.calls = append(s.calls, verifyCall{password: password, hash: encodedHash})

	if s.err != nil {
		return false, s.err
	}

	return s.matched, nil
}

func testLoginFoundUser() user.User {
	return user.User{
		ID:           uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60"),
		Username:     "alice_1",
		City:         testRegisterCity,
		PasswordHash: testLoginPasswordHash,
		CreatedAt:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

type loginStubs struct {
	users    *stubUserByUsername
	sessions *stubSessionCreator
	tokens   *stubTokenGenerator
	hasher   *stubTokenHasher
	verifier *stubPasswordVerifier
	logs     bytes.Buffer
}

func newLoginStubs(found user.User) *loginStubs {
	return &loginStubs{
		users:    &stubUserByUsername{found: found},
		sessions: &stubSessionCreator{},
		tokens:   &stubTokenGenerator{token: testLoginToken},
		hasher:   &stubTokenHasher{hash: testLoginTokenHash},
		verifier: &stubPasswordVerifier{matched: true},
	}
}

func (s *loginStubs) handler() http.Handler {
	return newLoginHandler(
		s.users,
		s.sessions,
		s.tokens.generate,
		s.hasher.hashToken,
		s.verifier.verify,
		func() time.Time { return fixedLoginNow },
		newTestLogger(slog.LevelInfo, &s.logs),
	)
}

const testLoginValidBody = `{"username":"  Alice_1  ","password":"` + testLoginPassword + `"}`

func newLoginRequest(body, contentType string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, loginPath, strings.NewReader(body))

	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	return request
}

func assertLoginJSONError(t *testing.T, response *httptest.ResponseRecorder, wantStatus int, wantMessage string) {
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
		t.Errorf("response body = %v, want {\"error\":%q}", payload, wantMessage)
	}
}

func assertNoLoginCalls(t *testing.T, stubs *loginStubs) {
	t.Helper()

	if len(stubs.users.calls) != 0 {
		t.Errorf("lookup calls = %q, want none", stubs.users.calls)
	}
	if len(stubs.verifier.calls) != 0 {
		t.Errorf("verifier calls = %+v, want none", stubs.verifier.calls)
	}
	if stubs.tokens.calls != 0 {
		t.Errorf("token generator calls = %d, want none", stubs.tokens.calls)
	}
	if len(stubs.hasher.calls) != 0 {
		t.Errorf("token hasher calls = %q, want none", stubs.hasher.calls)
	}
	if len(stubs.sessions.calls) != 0 {
		t.Errorf("session creator calls = %d, want none", len(stubs.sessions.calls))
	}
}

func TestLoginHandlerSuccess(t *testing.T) {
	t.Parallel()

	found := testLoginFoundUser()
	stubs := newLoginStubs(found)

	response := httptest.NewRecorder()
	stubs.handler().ServeHTTP(response, newLoginRequest(testLoginValidBody, "application/json"))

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

	wantKeys := map[string]bool{"access_token": true, "expires_at": true}
	if len(payload) != len(wantKeys) {
		t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
	}
	for key := range wantKeys {
		if _, ok := payload[key]; !ok {
			t.Errorf("response missing key %q; body = %s", key, response.Body.String())
		}
	}

	if payload["access_token"] != testLoginToken {
		t.Errorf("response access_token = %v, want %q", payload["access_token"], testLoginToken)
	}

	rawExpiresAt, ok := payload["expires_at"].(string)
	if !ok {
		t.Fatalf("response expires_at = %v, want string", payload["expires_at"])
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, rawExpiresAt)
	if err != nil {
		t.Fatalf("response expires_at %q is not RFC3339Nano: %v", rawExpiresAt, err)
	}
	wantExpiresAt := fixedLoginNow.Add(accessTokenTTL)
	if !expiresAt.Equal(wantExpiresAt) {
		t.Errorf("response expires_at = %v, want %v", expiresAt, wantExpiresAt)
	}

	if len(stubs.users.calls) != 1 || stubs.users.calls[0] != "alice_1" {
		t.Errorf("lookup calls = %q, want exactly [alice_1]", stubs.users.calls)
	}
	if len(stubs.verifier.calls) != 1 || stubs.verifier.calls[0] != (verifyCall{password: testLoginPassword, hash: testLoginPasswordHash}) {
		t.Errorf("verifier calls = %+v, want one call with raw password and stored hash", stubs.verifier.calls)
	}
	if stubs.tokens.calls != 1 {
		t.Errorf("token generator calls = %d, want 1", stubs.tokens.calls)
	}
	if len(stubs.hasher.calls) != 1 || stubs.hasher.calls[0] != testLoginToken {
		t.Errorf("token hasher calls = %q, want exactly [%q]", stubs.hasher.calls, testLoginToken)
	}
	if len(stubs.sessions.calls) != 1 {
		t.Fatalf("session creator calls = %d, want 1", len(stubs.sessions.calls))
	}
	wantParams := session.CreateSessionParams{
		UserID:    found.ID,
		TokenHash: testLoginTokenHash,
		ExpiresAt: wantExpiresAt,
	}
	if stubs.sessions.calls[0] != wantParams {
		t.Errorf("session params = %+v, want %+v", stubs.sessions.calls[0], wantParams)
	}

	responseText := response.Body.String()
	assertNoSecretLeaks(t, responseText,
		testLoginPassMarker, testLoginPasswordHash, testLoginPasswordHashMarker,
		testLoginTokenHash, testLoginTokenHashMarker, "alice", "password_hash", "hash")
	if got := strings.Count(responseText, testLoginToken); got != 1 {
		t.Errorf("response contains access token %d times, want exactly once; body = %s", got, responseText)
	}

	records := decodeLogRecords(t, &stubs.logs)
	loggedIn := messageRecords(records, "user logged in")
	if len(loggedIn) != 1 {
		t.Fatalf("user logged in log records = %d, want 1; logs = %s", len(loggedIn), stubs.logs.String())
	}
	if loggedIn[0]["user_id"] != found.ID.String() {
		t.Errorf("log user_id = %v, want %q", loggedIn[0]["user_id"], found.ID.String())
	}
	rawLogExpiresAt, ok := loggedIn[0]["expires_at"].(string)
	if !ok {
		t.Fatalf("log expires_at = %v, want string", loggedIn[0]["expires_at"])
	}
	logExpiresAt, err := time.Parse(time.RFC3339Nano, rawLogExpiresAt)
	if err != nil {
		t.Fatalf("log expires_at %q is not RFC3339Nano: %v", rawLogExpiresAt, err)
	}
	if !logExpiresAt.Equal(wantExpiresAt) {
		t.Errorf("log expires_at = %v, want %v", logExpiresAt, wantExpiresAt)
	}

	assertNoSecretLeaks(t, stubs.logs.String(),
		testLoginPassMarker, testLoginPasswordHash, testLoginPasswordHashMarker,
		testLoginToken, testLoginTokenMarker, testLoginTokenHash, testLoginTokenHashMarker,
		"alice", "password_hash", "access_token")
}

func TestLoginHandlerRejectsInvalidRequests(t *testing.T) {
	t.Parallel()

	tooLongUsername := strings.Repeat("a", 33)

	tests := []struct {
		name string
		body string
	}{
		{name: "malformed json", body: `{"username":`},
		{name: "empty object", body: `{}`},
		{name: "unknown extra field", body: `{"username":"alice_1","password":"password123","extra":true}`},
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

			stubs := newLoginStubs(testLoginFoundUser())
			response := httptest.NewRecorder()

			stubs.handler().ServeHTTP(response, newLoginRequest(tc.body, "application/json"))

			assertLoginJSONError(t, response, http.StatusBadRequest, "invalid request")
			assertNoLoginCalls(t, stubs)
			assertNoSecretLeaks(t, stubs.logs.String(), "user logged in",
				"password123", "alice", testLoginPassMarker, testLoginToken, testLoginTokenHash)
		})
	}
}

func TestLoginHandlerContentType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		contentType string
		wantStatus  int
	}{
		{name: "missing content type", contentType: "", wantStatus: http.StatusUnsupportedMediaType},
		{name: "plain text", contentType: "text/plain", wantStatus: http.StatusUnsupportedMediaType},
		{name: "json with charset parameter", contentType: "application/json; charset=utf-8", wantStatus: http.StatusOK},
		{name: "json media type case insensitive", contentType: "Application/JSON", wantStatus: http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stubs := newLoginStubs(testLoginFoundUser())
			response := httptest.NewRecorder()

			stubs.handler().ServeHTTP(response, newLoginRequest(testLoginValidBody, tc.contentType))

			if tc.wantStatus == http.StatusUnsupportedMediaType {
				assertLoginJSONError(t, response, http.StatusUnsupportedMediaType, "unsupported media type")
				assertNoLoginCalls(t, stubs)
				assertNoSecretLeaks(t, stubs.logs.String(), "user logged in", testLoginPassMarker, testLoginToken)
				return
			}

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
			}
		})
	}
}

func TestLoginHandlerBodyTooLarge(t *testing.T) {
	t.Parallel()

	bigBody := `{"username":"` + strings.Repeat("a", 20*1024) + `","password":"` + testLoginPassword + `"}`
	if len(bigBody) <= 16<<10 {
		t.Fatalf("test fixture body length = %d, want > %d", len(bigBody), 16<<10)
	}

	stubs := newLoginStubs(testLoginFoundUser())
	response := httptest.NewRecorder()

	stubs.handler().ServeHTTP(response, newLoginRequest(bigBody, "application/json"))

	assertLoginJSONError(t, response, http.StatusRequestEntityTooLarge, "request body too large")
	assertNoLoginCalls(t, stubs)
	assertNoSecretLeaks(t, response.Body.String(), testLoginPassMarker, testLoginToken, testLoginTokenHash, "aaaa")
	assertNoSecretLeaks(t, stubs.logs.String(), "user logged in", testLoginPassMarker, testLoginToken, testLoginTokenHash, "aaaa")
}

func TestLoginHandlerTrailingJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "second object", body: testLoginValidBody + `{}`, wantStatus: http.StatusBadRequest},
		{name: "trailing garbage", body: testLoginValidBody + `garbage`, wantStatus: http.StatusBadRequest},
		{name: "trailing number", body: testLoginValidBody + `123`, wantStatus: http.StatusBadRequest},
		{name: "trailing whitespace accepted", body: testLoginValidBody + " \n\t", wantStatus: http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stubs := newLoginStubs(testLoginFoundUser())
			response := httptest.NewRecorder()

			stubs.handler().ServeHTTP(response, newLoginRequest(tc.body, "application/json"))

			if tc.wantStatus == http.StatusBadRequest {
				assertLoginJSONError(t, response, http.StatusBadRequest, "invalid request")
				assertNoLoginCalls(t, stubs)
				assertNoSecretLeaks(t, stubs.logs.String(), "user logged in", testLoginPassMarker, testLoginToken)
				return
			}

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, tc.wantStatus, response.Body.String())
			}
		})
	}
}

func TestLoginHandlerInvalidCredentials(t *testing.T) {
	t.Parallel()

	t.Run("unknown username", func(t *testing.T) {
		t.Parallel()

		stubs := newLoginStubs(user.User{})
		stubs.users.err = fmt.Errorf("get user by username: %w: %w", user.ErrNotFound, pgx.ErrNoRows)
		response := httptest.NewRecorder()

		stubs.handler().ServeHTTP(response, newLoginRequest(testLoginValidBody, "application/json"))

		assertLoginJSONError(t, response, http.StatusUnauthorized, "invalid credentials")
		assertNoSecretLeaks(t, response.Body.String(), testLoginPassMarker, testLoginToken, testLoginTokenHash, "alice", "password_hash")

		if len(stubs.verifier.calls) != 1 || stubs.verifier.calls[0] != (verifyCall{password: testLoginPassword, hash: dummyPasswordHash}) {
			t.Errorf("verifier calls = %+v, want one dummy-hash verification", stubs.verifier.calls)
		}
		if stubs.tokens.calls != 0 {
			t.Errorf("token generator calls = %d, want 0", stubs.tokens.calls)
		}
		if len(stubs.sessions.calls) != 0 {
			t.Errorf("session creator calls = %d, want 0", len(stubs.sessions.calls))
		}

		records := decodeLogRecords(t, &stubs.logs)
		if loggedIn := messageRecords(records, "user logged in"); len(loggedIn) != 0 {
			t.Errorf("user logged in log records = %d, want none; logs = %s", len(loggedIn), stubs.logs.String())
		}
		assertNoSecretLeaks(t, stubs.logs.String(), testLoginPassMarker, testLoginToken, testLoginTokenHash, "alice", "password_hash")
	})

	t.Run("wrong password", func(t *testing.T) {
		t.Parallel()

		stubs := newLoginStubs(testLoginFoundUser())
		stubs.verifier.matched = false
		response := httptest.NewRecorder()

		stubs.handler().ServeHTTP(response, newLoginRequest(testLoginValidBody, "application/json"))

		assertLoginJSONError(t, response, http.StatusUnauthorized, "invalid credentials")
		assertNoSecretLeaks(t, response.Body.String(), testLoginPassMarker, testLoginPasswordHash, testLoginToken, testLoginTokenHash, "alice")

		if len(stubs.verifier.calls) != 1 || stubs.verifier.calls[0] != (verifyCall{password: testLoginPassword, hash: testLoginPasswordHash}) {
			t.Errorf("verifier calls = %+v, want one call with raw password and stored hash", stubs.verifier.calls)
		}
		if stubs.tokens.calls != 0 {
			t.Errorf("token generator calls = %d, want 0", stubs.tokens.calls)
		}
		if len(stubs.sessions.calls) != 0 {
			t.Errorf("session creator calls = %d, want 0", len(stubs.sessions.calls))
		}

		records := decodeLogRecords(t, &stubs.logs)
		if loggedIn := messageRecords(records, "user logged in"); len(loggedIn) != 0 {
			t.Errorf("user logged in log records = %d, want none; logs = %s", len(loggedIn), stubs.logs.String())
		}
		assertNoSecretLeaks(t, stubs.logs.String(), testLoginPassMarker, testLoginPasswordHash, "alice", "password_hash")
	})

	t.Run("identical neutral response", func(t *testing.T) {
		t.Parallel()

		unknownStubs := newLoginStubs(user.User{})
		unknownStubs.users.err = fmt.Errorf("get user by username: %w: %w", user.ErrNotFound, pgx.ErrNoRows)
		unknownResponse := httptest.NewRecorder()
		unknownStubs.handler().ServeHTTP(unknownResponse, newLoginRequest(testLoginValidBody, "application/json"))

		wrongStubs := newLoginStubs(testLoginFoundUser())
		wrongStubs.verifier.matched = false
		wrongResponse := httptest.NewRecorder()
		wrongStubs.handler().ServeHTTP(wrongResponse, newLoginRequest(testLoginValidBody, "application/json"))

		if unknownResponse.Code != http.StatusUnauthorized || wrongResponse.Code != http.StatusUnauthorized {
			t.Fatalf("statuses = %d, %d, want both %d", unknownResponse.Code, wrongResponse.Code, http.StatusUnauthorized)
		}
		if unknownResponse.Body.String() != wrongResponse.Body.String() {
			t.Errorf("bodies differ: unknown = %q, wrong password = %q", unknownResponse.Body.String(), wrongResponse.Body.String())
		}
		if unknownResponse.Body.String() != "{\"error\":\"invalid credentials\"}\n" &&
			strings.TrimSpace(unknownResponse.Body.String()) != `{"error":"invalid credentials"}` {
			t.Errorf("body = %q, want neutral invalid credentials error", unknownResponse.Body.String())
		}
	})
}

func TestLoginHandlerInternalErrors(t *testing.T) {
	t.Parallel()

	lookupErr := errors.New("lookup db marker")
	verifyErr := errors.New("verify hash marker")
	tokenErr := errors.New("generate token marker")
	sessionErr := errors.New("insert session marker")

	tests := []struct {
		name             string
		lookupErr        error
		verifyErr        error
		tokenErr         error
		sessionErr       error
		wantVerifyCalls  int
		wantTokenCalls   int
		wantSessionCalls int
	}{
		{name: "lookup failure", lookupErr: lookupErr, wantVerifyCalls: 0, wantTokenCalls: 0, wantSessionCalls: 0},
		{name: "verify failure", verifyErr: verifyErr, wantVerifyCalls: 1, wantTokenCalls: 0, wantSessionCalls: 0},
		{name: "token generator failure", tokenErr: tokenErr, wantVerifyCalls: 1, wantTokenCalls: 1, wantSessionCalls: 0},
		{name: "session create failure", sessionErr: sessionErr, wantVerifyCalls: 1, wantTokenCalls: 1, wantSessionCalls: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stubs := newLoginStubs(testLoginFoundUser())
			stubs.users.err = tc.lookupErr
			stubs.verifier.err = tc.verifyErr
			stubs.tokens.err = tc.tokenErr
			stubs.sessions.err = tc.sessionErr

			response := httptest.NewRecorder()
			stubs.handler().ServeHTTP(response, newLoginRequest(testLoginValidBody, "application/json"))

			assertLoginJSONError(t, response, http.StatusInternalServerError, "internal server error")
			assertNoSecretLeaks(t, response.Body.String(),
				"marker", "closed pool", "127.0.0.1", "postgres",
				testLoginPassMarker, testLoginPasswordHash, testLoginPasswordHashMarker,
				testLoginToken, testLoginTokenMarker, testLoginTokenHash, testLoginTokenHashMarker,
				"alice", "password_hash")

			if len(stubs.verifier.calls) != tc.wantVerifyCalls {
				t.Errorf("verifier calls = %d, want %d", len(stubs.verifier.calls), tc.wantVerifyCalls)
			}
			if stubs.tokens.calls != tc.wantTokenCalls {
				t.Errorf("token generator calls = %d, want %d", stubs.tokens.calls, tc.wantTokenCalls)
			}
			if len(stubs.sessions.calls) != tc.wantSessionCalls {
				t.Errorf("session creator calls = %d, want %d", len(stubs.sessions.calls), tc.wantSessionCalls)
			}

			records := decodeLogRecords(t, &stubs.logs)
			if loggedIn := messageRecords(records, "user logged in"); len(loggedIn) != 0 {
				t.Errorf("user logged in log records = %d, want none; logs = %s", len(loggedIn), stubs.logs.String())
			}

			failed := messageRecords(records, "user login failed")
			if len(failed) != 1 {
				t.Fatalf("user login failed log records = %d, want 1; logs = %s", len(failed), stubs.logs.String())
			}
			if failed[0]["level"] != "ERROR" {
				t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
			}

			wantErr := tc.lookupErr
			if wantErr == nil {
				wantErr = tc.verifyErr
			}
			if wantErr == nil {
				wantErr = tc.tokenErr
			}
			if wantErr == nil {
				wantErr = tc.sessionErr
			}
			if failed[0]["error"] != wantErr.Error() {
				t.Errorf("error log error = %v, want %q", failed[0]["error"], wantErr.Error())
			}

			assertNoSecretLeaks(t, stubs.logs.String(),
				testLoginPassMarker, testLoginPasswordHash, testLoginPasswordHashMarker,
				testLoginToken, testLoginTokenMarker, testLoginTokenHash, testLoginTokenHashMarker,
				"alice", "password_hash")
		})
	}
}

func TestLoginRouteMethodAndNotFound(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	t.Run("method not allowed", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequest(http.MethodGet, loginPath, nil)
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

	t.Run("register route remains public and does not touch nil pool", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newRegisterRequest(`{}`, "application/json"))

		if response.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusBadRequest, response.Body.String())
		}
	})
}

func TestDummyPasswordHashIsValid(t *testing.T) {
	t.Parallel()

	matched, err := auth.VerifyPassword("wrong-password-marker", dummyPasswordHash)
	if errors.Is(err, auth.ErrMalformedHash) {
		t.Fatalf("VerifyPassword(dummyPasswordHash) error = %v, want valid hash", err)
	}
	if err != nil {
		t.Fatalf("VerifyPassword(dummyPasswordHash) error = %v, want nil", err)
	}
	if matched {
		t.Fatal("VerifyPassword(wrong-password-marker, dummyPasswordHash) = true, want false")
	}
}

func TestLoginRouteRateLimited(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	validBody := `{"username":"alice_1","password":"` + testLoginPassword + `"}`

	for i := 0; i < authRateLimitRequests; i++ {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newLoginRequest(validBody, ""))

		if response.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("request #%d status = %d, want %d; body = %s", i+1, response.Code, http.StatusUnsupportedMediaType, response.Body.String())
		}
	}

	limited := httptest.NewRecorder()
	handler.ServeHTTP(limited, newLoginRequest(validBody, "application/json"))

	assertMiddlewareJSONError(t, limited, http.StatusTooManyRequests, "too many requests")

	retryAfter := limited.Header().Get("Retry-After")
	if seconds, err := strconv.Atoi(retryAfter); err != nil || seconds < 1 {
		t.Errorf("Retry-After = %q, want positive integer seconds", retryAfter)
	}

	other := httptest.NewRecorder()
	handler.ServeHTTP(other, newRegisterRequest(`{"username":"alice_1","password":"password-value"}`, ""))

	if other.Code != http.StatusUnsupportedMediaType {
		t.Errorf("register route status = %d, want %d (independent limiter)", other.Code, http.StatusUnsupportedMediaType)
	}
}

func TestAccessTokenTTLIsOneDay(t *testing.T) {
	t.Parallel()

	if accessTokenTTL != 24*time.Hour {
		t.Fatalf("accessTokenTTL = %v, want %v", accessTokenTTL, 24*time.Hour)
	}
}
