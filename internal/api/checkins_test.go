package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/checkin"
	"truscheck/internal/config"
)

const (
	testCheckInTokenMarker    = "checkin-token-marker"
	testCheckInPasswordMarker = "checkin-password-marker"
	testCheckInCooldown       = time.Hour
)

var (
	testCheckInUserID    = uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")
	testCheckInID        = uuid.MustParse("0f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f61")
	testCheckInCreatedAt = time.Date(2026, 12, 27, 10, 11, 12, 123456000, time.UTC)
)

type stubCheckInCreator struct {
	calls   []checkin.CreateCheckInParams
	created checkin.CheckIn
	err     error
}

func (s *stubCheckInCreator) Create(_ context.Context, params checkin.CreateCheckInParams) (checkin.CheckIn, error) {
	s.calls = append(s.calls, params)

	if s.err != nil {
		return checkin.CheckIn{}, s.err
	}

	return s.created, nil
}

func newCheckInRequest(body, contentType string, userID *uuid.UUID) *http.Request {
	request := httptest.NewRequest(http.MethodPost, checkInsPath, strings.NewReader(body))

	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	if userID != nil {
		request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, *userID))
	}

	return request
}

func assertCheckInJSONError(t *testing.T, response *httptest.ResponseRecorder, wantStatus int, wantMessage string) {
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

func assertCheckInCooldownError(t *testing.T, response *httptest.ResponseRecorder, wantRetryAfter string) {
	t.Helper()

	assertCheckInJSONError(t, response, http.StatusTooManyRequests, "check-in cooldown active")

	if got := response.Header().Get("Retry-After"); got != wantRetryAfter {
		t.Errorf("Retry-After = %q, want %q", got, wantRetryAfter)
	}
}

func TestCheckInHandlerSuccess(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status checkin.Status
	}{
		{name: "wearing underwear", status: checkin.StatusWearingUnderwear},
		{name: "not wearing underwear", status: checkin.StatusNotWearingUnderwear},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInCreator{created: checkin.CheckIn{
				ID:        testCheckInID,
				UserID:    testCheckInUserID,
				Status:    tc.status,
				CreatedAt: testCheckInCreatedAt,
			}}
			var logs bytes.Buffer
			handler := newCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			request := newCheckInRequest(`{"status":"`+string(tc.status)+`"}`, "application/json", &testCheckInUserID)
			request.Header.Set("Authorization", "Bearer "+testCheckInTokenMarker)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusCreated {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusCreated, response.Body.String())
			}
			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			if got := response.Header().Get("Retry-After"); got != "" {
				t.Errorf("Retry-After = %q, want empty on 201", got)
			}

			var payload map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
			}

			wantKeys := map[string]bool{"id": true, "status": true, "created_at": true}
			if len(payload) != len(wantKeys) {
				t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
			}
			for key := range wantKeys {
				if _, ok := payload[key]; !ok {
					t.Errorf("response missing key %q; body = %s", key, response.Body.String())
				}
			}

			if payload["id"] != testCheckInID.String() {
				t.Errorf("response id = %v, want %q", payload["id"], testCheckInID.String())
			}
			if payload["status"] != string(tc.status) {
				t.Errorf("response status = %v, want %q", payload["status"], tc.status)
			}

			rawCreatedAt, ok := payload["created_at"].(string)
			if !ok {
				t.Fatalf("response created_at = %v, want string", payload["created_at"])
			}
			createdAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
			if err != nil {
				t.Fatalf("response created_at %q is not RFC3339Nano: %v", rawCreatedAt, err)
			}
			if !createdAt.Equal(testCheckInCreatedAt) {
				t.Errorf("response created_at = %v, want %v", createdAt, testCheckInCreatedAt)
			}
			if createdAt.Location() != time.UTC {
				t.Errorf("response created_at location = %v, want time.UTC", createdAt.Location())
			}

			if len(stub.calls) != 1 {
				t.Fatalf("creator calls = %d, want 1", len(stub.calls))
			}
			wantParams := checkin.CreateCheckInParams{UserID: testCheckInUserID, Status: tc.status, Cooldown: testCheckInCooldown}
			if stub.calls[0] != wantParams {
				t.Errorf("creator params = %+v, want %+v", stub.calls[0], wantParams)
			}

			records := decodeLogRecords(t, &logs)
			createdLogs := messageRecords(records, "check-in created")
			if len(createdLogs) != 1 {
				t.Fatalf("check-in created log records = %d, want 1; logs = %s", len(createdLogs), logs.String())
			}
			if createdLogs[0]["check_in_id"] != testCheckInID.String() {
				t.Errorf("log check_in_id = %v, want %q", createdLogs[0]["check_in_id"], testCheckInID.String())
			}
			if createdLogs[0]["user_id"] != testCheckInUserID.String() {
				t.Errorf("log user_id = %v, want %q", createdLogs[0]["user_id"], testCheckInUserID.String())
			}
			if createdLogs[0]["status"] != string(tc.status) {
				t.Errorf("log status = %v, want %q", createdLogs[0]["status"], tc.status)
			}
			rawLogCreatedAt, ok := createdLogs[0]["created_at"].(string)
			if !ok {
				t.Fatalf("log created_at = %v, want string", createdLogs[0]["created_at"])
			}
			logCreatedAt, err := time.Parse(time.RFC3339Nano, rawLogCreatedAt)
			if err != nil {
				t.Fatalf("log created_at %q is not RFC3339Nano: %v", rawLogCreatedAt, err)
			}
			if !logCreatedAt.Equal(testCheckInCreatedAt) || logCreatedAt.Location() != time.UTC {
				t.Errorf("log created_at = %v, want %v UTC", logCreatedAt, testCheckInCreatedAt)
			}
			if failed := messageRecords(records, "check-in creation failed"); len(failed) != 0 {
				t.Errorf("check-in creation failed log records = %d, want none; logs = %s", len(failed), logs.String())
			}

			assertNoSecretLeaks(t, response.Body.String(), testCheckInTokenMarker, testCheckInPasswordMarker, "user_id")
			assertNoSecretLeaks(t, logs.String(), testCheckInTokenMarker, testCheckInPasswordMarker)
		})
	}
}

func TestCheckInHandlerRejectsInvalidRequests(t *testing.T) {
	t.Parallel()

	otherUserID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	leakedMarkers := []string{
		"wearing_socks", "Wearing_Underwear", " wearing_underwear",
		"status-marker-xyz", otherUserID.String(), "2000-01-01T00:00:00Z",
	}

	tests := []struct {
		name string
		body string
	}{
		{name: "malformed json", body: `{"status":`},
		{name: "empty object", body: `{}`},
		{name: "empty status", body: `{"status":""}`},
		{name: "unknown status", body: `{"status":"wearing_socks"}`},
		{name: "mixed case status", body: `{"status":"Wearing_Underwear"}`},
		{name: "leading whitespace status", body: `{"status":" wearing_underwear"}`},
		{name: "marker status", body: `{"status":"status-marker-xyz"}`},
		{name: "boolean status", body: `{"status":true}`},
		{name: "numeric status", body: `{"status":1}`},
		{name: "null status", body: `{"status":null}`},
		{name: "array body", body: `["wearing_underwear"]`},
		{name: "extra user_id field", body: `{"status":"wearing_underwear","user_id":"` + otherUserID.String() + `"}`},
		{name: "extra created_at field", body: `{"status":"wearing_underwear","created_at":"2000-01-01T00:00:00Z"}`},
		{name: "extra id field", body: `{"status":"wearing_underwear","id":"` + otherUserID.String() + `"}`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInCreator{created: checkin.CheckIn{
				ID:        testCheckInID,
				UserID:    testCheckInUserID,
				Status:    checkin.StatusWearingUnderwear,
				CreatedAt: testCheckInCreatedAt,
			}}
			var logs bytes.Buffer
			handler := newCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newCheckInRequest(tc.body, "application/json", &testCheckInUserID))

			assertCheckInJSONError(t, response, http.StatusBadRequest, "invalid request")
			if len(stub.calls) != 0 {
				t.Errorf("creator calls = %d, want none", len(stub.calls))
			}

			records := decodeLogRecords(t, &logs)
			if created := messageRecords(records, "check-in created"); len(created) != 0 {
				t.Errorf("check-in created log records = %d, want none; logs = %s", len(created), logs.String())
			}

			assertNoSecretLeaks(t, response.Body.String(), leakedMarkers...)
			assertNoSecretLeaks(t, logs.String(), leakedMarkers...)
			assertNoSecretLeaks(t, logs.String(), "check-in created")
		})
	}
}

func TestCheckInHandlerContentType(t *testing.T) {
	t.Parallel()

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

			stub := &stubCheckInCreator{created: checkin.CheckIn{
				ID:        testCheckInID,
				UserID:    testCheckInUserID,
				Status:    checkin.StatusWearingUnderwear,
				CreatedAt: testCheckInCreatedAt,
			}}
			var logs bytes.Buffer
			handler := newCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newCheckInRequest(`{"status":"wearing_underwear"}`, tc.contentType, &testCheckInUserID))

			if tc.wantStatus == http.StatusUnsupportedMediaType {
				assertCheckInJSONError(t, response, http.StatusUnsupportedMediaType, "unsupported media type")
				if len(stub.calls) != 0 {
					t.Errorf("creator calls = %d, want none", len(stub.calls))
				}
				records := decodeLogRecords(t, &logs)
				if created := messageRecords(records, "check-in created"); len(created) != 0 {
					t.Errorf("check-in created log records = %d, want none; logs = %s", len(created), logs.String())
				}
				return
			}

			if response.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, tc.wantStatus, response.Body.String())
			}
			if len(stub.calls) != 1 {
				t.Errorf("creator calls = %d, want 1", len(stub.calls))
			}
		})
	}
}

func TestCheckInHandlerBodyTooLarge(t *testing.T) {
	t.Parallel()

	bigBody := `{"status":"wearing_underwear"}` + strings.Repeat(" ", 20*1024) + "big-body-marker"
	if len(bigBody) <= maxJSONBodyBytes {
		t.Fatalf("test fixture body length = %d, want > %d", len(bigBody), maxJSONBodyBytes)
	}

	stub := &stubCheckInCreator{created: checkin.CheckIn{
		ID:        testCheckInID,
		UserID:    testCheckInUserID,
		Status:    checkin.StatusWearingUnderwear,
		CreatedAt: testCheckInCreatedAt,
	}}
	var logs bytes.Buffer
	handler := newCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, newCheckInRequest(bigBody, "application/json", &testCheckInUserID))

	assertCheckInJSONError(t, response, http.StatusRequestEntityTooLarge, "request body too large")
	if len(stub.calls) != 0 {
		t.Errorf("creator calls = %d, want none", len(stub.calls))
	}

	assertNoSecretLeaks(t, response.Body.String(), "big-body-marker", "wearing_underwear")
	assertNoSecretLeaks(t, logs.String(), "big-body-marker", "wearing_underwear", "check-in created")
}

func TestCheckInHandlerTrailingJSON(t *testing.T) {
	t.Parallel()

	const validBody = `{"status":"wearing_underwear"}`

	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "second object", body: validBody + `{}`, wantStatus: http.StatusBadRequest},
		{name: "trailing garbage", body: validBody + `garbage`, wantStatus: http.StatusBadRequest},
		{name: "trailing number", body: validBody + `123`, wantStatus: http.StatusBadRequest},
		{name: "trailing whitespace accepted", body: validBody + " \n\t", wantStatus: http.StatusCreated},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInCreator{created: checkin.CheckIn{
				ID:        testCheckInID,
				UserID:    testCheckInUserID,
				Status:    checkin.StatusWearingUnderwear,
				CreatedAt: testCheckInCreatedAt,
			}}
			var logs bytes.Buffer
			handler := newCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newCheckInRequest(tc.body, "application/json", &testCheckInUserID))

			if tc.wantStatus == http.StatusBadRequest {
				assertCheckInJSONError(t, response, http.StatusBadRequest, "invalid request")
				if len(stub.calls) != 0 {
					t.Errorf("creator calls = %d, want none", len(stub.calls))
				}
				records := decodeLogRecords(t, &logs)
				if created := messageRecords(records, "check-in created"); len(created) != 0 {
					t.Errorf("check-in created log records = %d, want none; logs = %s", len(created), logs.String())
				}
				assertNoSecretLeaks(t, response.Body.String(), "garbage", "wearing_underwear")
				assertNoSecretLeaks(t, logs.String(), "garbage", "wearing_underwear")
				return
			}

			if response.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, tc.wantStatus, response.Body.String())
			}
			if len(stub.calls) != 1 {
				t.Errorf("creator calls = %d, want 1", len(stub.calls))
			}
		})
	}
}

func TestCheckInHandlerRequiresUserFromContext(t *testing.T) {
	t.Parallel()

	nilUserID := uuid.Nil
	tests := []struct {
		name   string
		userID *uuid.UUID
	}{
		{name: "missing context user", userID: nil},
		{name: "nil uuid context user", userID: &nilUserID},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInCreator{created: checkin.CheckIn{
				ID:        testCheckInID,
				UserID:    testCheckInUserID,
				Status:    checkin.StatusWearingUnderwear,
				CreatedAt: testCheckInCreatedAt,
			}}
			var logs bytes.Buffer
			handler := newCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newCheckInRequest(`{"status":"wearing_underwear"}`, "application/json", tc.userID))

			assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			if len(stub.calls) != 0 {
				t.Errorf("creator calls = %d, want none", len(stub.calls))
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
		})
	}
}

func TestCheckInHandlerRepositoryError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{name: "generic error", err: errors.New("generic failure marker")},
		{name: "deadline exceeded", err: fmt.Errorf("create check-in: %w", context.DeadlineExceeded)},
		{name: "closed pool with db details", err: errors.New("closed pool: db-secret-marker host=127.0.0.1 db=postgres")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInCreator{err: tc.err}
			var logs bytes.Buffer
			handler := newCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newCheckInRequest(`{"status":"wearing_underwear"}`, "application/json", &testCheckInUserID))

			assertCheckInJSONError(t, response, http.StatusInternalServerError, "internal server error")
			if got := response.Header().Get("Retry-After"); got != "" {
				t.Errorf("Retry-After = %q, want empty on 500", got)
			}
			if len(stub.calls) != 1 {
				t.Errorf("creator calls = %d, want 1", len(stub.calls))
			}

			assertNoSecretLeaks(t, response.Body.String(),
				"generic failure marker", "deadline", "closed pool", "db-secret-marker",
				"127.0.0.1", "postgres", "wearing_underwear")

			records := decodeLogRecords(t, &logs)
			if created := messageRecords(records, "check-in created"); len(created) != 0 {
				t.Errorf("check-in created log records = %d, want none; logs = %s", len(created), logs.String())
			}

			failed := messageRecords(records, "check-in creation failed")
			if len(failed) != 1 {
				t.Fatalf("check-in creation failed log records = %d, want 1; logs = %s", len(failed), logs.String())
			}
			if failed[0]["level"] != "ERROR" {
				t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
			}
			if failed[0]["error"] != tc.err.Error() {
				t.Errorf("error log error = %v, want %q", failed[0]["error"], tc.err.Error())
			}

			assertNoSecretLeaks(t, logs.String(), "wearing_underwear", "status-marker-xyz")
		})
	}
}

func TestCheckInHandlerCooldown(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		err            error
		wantRetryAfter string
	}{
		{
			name:           "zero retry after",
			err:            &checkin.CooldownError{RetryAfter: 0},
			wantRetryAfter: "1",
		},
		{
			name:           "negative retry after",
			err:            &checkin.CooldownError{RetryAfter: -5 * time.Second},
			wantRetryAfter: "1",
		},
		{
			name:           "sub-second retry after",
			err:            &checkin.CooldownError{RetryAfter: time.Millisecond},
			wantRetryAfter: "1",
		},
		{
			name:           "exact one second",
			err:            &checkin.CooldownError{RetryAfter: time.Second},
			wantRetryAfter: "1",
		},
		{
			name:           "one second and one millisecond",
			err:            &checkin.CooldownError{RetryAfter: time.Second + time.Millisecond},
			wantRetryAfter: "2",
		},
		{
			name:           "one and a half seconds",
			err:            &checkin.CooldownError{RetryAfter: 1500 * time.Millisecond},
			wantRetryAfter: "2",
		},
		{
			name:           "forty five seconds",
			err:            &checkin.CooldownError{RetryAfter: 45 * time.Second},
			wantRetryAfter: "45",
		},
		{
			name:           "one hour",
			err:            &checkin.CooldownError{RetryAfter: time.Hour},
			wantRetryAfter: "3600",
		},
		{
			name:           "ninety minutes",
			err:            &checkin.CooldownError{RetryAfter: 90 * time.Minute},
			wantRetryAfter: "5400",
		},
		{
			name:           "wrapped cooldown error",
			err:            fmt.Errorf("create check-in: %w", &checkin.CooldownError{RetryAfter: 45 * time.Second}),
			wantRetryAfter: "45",
		},
		{
			name:           "maximum duration",
			err:            &checkin.CooldownError{RetryAfter: time.Duration(math.MaxInt64)},
			wantRetryAfter: "9223372037",
		},
	}

	statuses := []checkin.Status{checkin.StatusWearingUnderwear, checkin.StatusNotWearingUnderwear}

	for _, tc := range tests {
		for _, status := range statuses {
			t.Run(tc.name+"/"+string(status), func(t *testing.T) {
				t.Parallel()

				stub := &stubCheckInCreator{err: tc.err}
				var logs bytes.Buffer
				handler := newCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

				body := `{"status":"` + string(status) + `"}`
				request := newCheckInRequest(body, "application/json", &testCheckInUserID)
				request.Header.Set("Authorization", "Bearer "+testCheckInTokenMarker)
				response := httptest.NewRecorder()

				handler.ServeHTTP(response, request)

				assertCheckInCooldownError(t, response, tc.wantRetryAfter)

				if len(stub.calls) != 1 {
					t.Fatalf("creator calls = %d, want 1", len(stub.calls))
				}
				wantParams := checkin.CreateCheckInParams{
					UserID:   testCheckInUserID,
					Status:   status,
					Cooldown: testCheckInCooldown,
				}
				if stub.calls[0] != wantParams {
					t.Errorf("creator params = %+v, want %+v", stub.calls[0], wantParams)
				}

				records := decodeLogRecords(t, &logs)
				if created := messageRecords(records, "check-in created"); len(created) != 0 {
					t.Errorf("check-in created log records = %d, want none; logs = %s", len(created), logs.String())
				}
				if failed := messageRecords(records, "check-in creation failed"); len(failed) != 0 {
					t.Errorf("check-in creation failed log records = %d, want none; logs = %s", len(failed), logs.String())
				}

				assertNoSecretLeaks(t, response.Body.String(),
					testCheckInTokenMarker, testCheckInPasswordMarker, body)
				assertNoSecretLeaks(t, logs.String(),
					testCheckInTokenMarker, testCheckInPasswordMarker, body)
			})
		}
	}
}

func TestCheckInsRouteAuthAndMethod(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	t.Run("valid body without authorization is unauthorized", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newCheckInRequest(`{"status":"wearing_underwear"}`, "application/json", nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
		if got := response.Header().Get("Retry-After"); got != "" {
			t.Errorf("Retry-After = %q, want empty on 401", got)
		}
	})

	t.Run("basic authorization precedes content type", func(t *testing.T) {
		t.Parallel()

		request := newCheckInRequest(`{"status":"wearing_underwear"}`, "", nil)
		request.Header.Set("Authorization", "Basic abc")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("method not allowed", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequest(http.MethodGet, checkInsPath, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if response.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
		}
		if allow := response.Header().Get("Allow"); !strings.Contains(allow, http.MethodPost) {
			t.Errorf("Allow header = %q, want POST", allow)
		}
		if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
			t.Errorf("Content-Type = %q, want plain text", got)
		}
	})

	t.Run("unknown route", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequest(http.MethodPost, checkInsPath+"/unknown", strings.NewReader(`{"status":"wearing_underwear"}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if response.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
		}
		if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
			t.Errorf("Content-Type = %q, want plain text", got)
		}
	})

	t.Run("public health route remains reachable", func(t *testing.T) {
		t.Parallel()

		request := httptest.NewRequest(http.MethodGet, healthPath, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
		}
	})

	t.Run("public register route does not require authorization", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newRegisterRequest(`{}`, "application/json"))

		if response.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusBadRequest, response.Body.String())
		}
	})
}
