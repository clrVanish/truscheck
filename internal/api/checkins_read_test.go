package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"truscheck/internal/checkin"
	"truscheck/internal/config"
)

type stubCheckInLatest struct {
	calls     []uuid.UUID
	cooldowns []time.Duration
	latest    checkin.LatestState
	err       error
}

func (s *stubCheckInLatest) Latest(_ context.Context, userID uuid.UUID, cooldown time.Duration) (checkin.LatestState, error) {
	s.calls = append(s.calls, userID)
	s.cooldowns = append(s.cooldowns, cooldown)

	if s.err != nil {
		return checkin.LatestState{}, s.err
	}

	return s.latest, nil
}

func newReadRequest(method, target string, userID *uuid.UUID) *http.Request {
	request := httptest.NewRequest(method, target, nil)

	if userID != nil {
		request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, *userID))
	}

	return request
}

func TestCurrentCheckInHandlerFound(t *testing.T) {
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

			stub := &stubCheckInLatest{latest: checkin.LatestState{
				CheckIn: checkin.CheckIn{
					ID:        testCheckInID,
					UserID:    testCheckInUserID,
					Status:    tc.status,
					CreatedAt: testCheckInCreatedAt,
				},
				Remaining: 45 * time.Second,
			}}
			var logs bytes.Buffer
			handler := newCurrentCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, currentCheckInPath, &testCheckInUserID))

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

			wantKeys := map[string]bool{"id": true, "status": true, "created_at": true, "next_allowed_at": true, "remaining_seconds": true}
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
			if !strings.HasSuffix(rawCreatedAt, "Z") {
				t.Errorf("response created_at = %q, want UTC Z suffix", rawCreatedAt)
			}

			if got, ok := payload["remaining_seconds"].(float64); !ok || got != 45 {
				t.Errorf("remaining_seconds = %v, want 45", payload["remaining_seconds"])
			}
			rawNextAllowedAt, ok := payload["next_allowed_at"].(string)
			if !ok {
				t.Fatalf("next_allowed_at = %v, want string", payload["next_allowed_at"])
			}
			nextAllowedAt, err := time.Parse(time.RFC3339Nano, rawNextAllowedAt)
			if err != nil {
				t.Fatalf("next_allowed_at %q is not RFC3339Nano: %v", rawNextAllowedAt, err)
			}
			wantNextAllowedAt := testCheckInCreatedAt.Add(testCheckInCooldown)
			if !nextAllowedAt.Equal(wantNextAllowedAt) {
				t.Errorf("next_allowed_at = %v, want %v", nextAllowedAt, wantNextAllowedAt)
			}
			if nextAllowedAt.Location() != time.UTC || !strings.HasSuffix(rawNextAllowedAt, "Z") {
				t.Errorf("next_allowed_at = %q, want UTC Z", rawNextAllowedAt)
			}

			if len(stub.calls) != 1 {
				t.Fatalf("Latest calls = %d, want 1", len(stub.calls))
			}
			if stub.calls[0] != testCheckInUserID {
				t.Errorf("Latest user id = %v, want %v", stub.calls[0], testCheckInUserID)
			}
			if len(stub.cooldowns) != 1 || stub.cooldowns[0] != testCheckInCooldown {
				t.Errorf("Latest cooldowns = %v, want [%v]", stub.cooldowns, testCheckInCooldown)
			}

			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}

			assertNoSecretLeaks(t, response.Body.String(), "user_id", testCheckInUserID.String())
		})
	}
}

func TestCurrentCheckInHandlerNotFound(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{name: "not found", err: checkin.ErrNotFound},
		{name: "wrapped not found", err: fmt.Errorf("latest check-in: %w", checkin.ErrNotFound)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInLatest{err: tc.err}
			var logs bytes.Buffer
			handler := newCurrentCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, currentCheckInPath, &testCheckInUserID))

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

			wantKeys := map[string]bool{"id": true, "status": true, "created_at": true, "next_allowed_at": true, "remaining_seconds": true}
			if len(payload) != len(wantKeys) {
				t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
			}
			for _, key := range []string{"id", "status", "created_at", "next_allowed_at"} {
				value, ok := payload[key]
				if !ok {
					t.Errorf("response missing key %q; body = %s", key, response.Body.String())
					continue
				}
				if value != nil {
					t.Errorf("response %s = %v, want null", key, value)
				}
			}

			if got, ok := payload["remaining_seconds"].(float64); !ok || got != 0 {
				t.Errorf("remaining_seconds = %v, want 0", payload["remaining_seconds"])
			}

			if got := strings.Count(response.Body.String(), "null"); got != 4 {
				t.Errorf("response null count = %d, want 4; body = %s", got, response.Body.String())
			}
			assertNoSecretLeaks(t, response.Body.String(), "items")

			if len(stub.calls) != 1 {
				t.Fatalf("Latest calls = %d, want 1", len(stub.calls))
			}
			if stub.calls[0] != testCheckInUserID {
				t.Errorf("Latest user id = %v, want %v", stub.calls[0], testCheckInUserID)
			}

			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
		})
	}
}

func TestCurrentCheckInHandlerRepositoryError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{name: "generic error", err: errors.New("generic failure marker")},
		{name: "deadline exceeded", err: fmt.Errorf("latest check-in: %w", context.DeadlineExceeded)},
		{name: "closed pool with db details", err: errors.New("closed pool: db-secret-marker host=127.0.0.1 db=postgres")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInLatest{err: tc.err}
			var logs bytes.Buffer
			handler := newCurrentCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, currentCheckInPath, &testCheckInUserID))

			assertCheckInJSONError(t, response, http.StatusInternalServerError, "internal server error")
			if len(stub.calls) != 1 {
				t.Fatalf("Latest calls = %d, want 1", len(stub.calls))
			}

			assertNoSecretLeaks(t, response.Body.String(),
				"generic failure marker", "deadline", "closed pool", "db-secret-marker",
				"127.0.0.1", "postgres", "wearing_underwear", testCheckInUserID.String())

			records := decodeLogRecords(t, &logs)
			failed := messageRecords(records, "check-in current state failed")
			if len(failed) != 1 {
				t.Fatalf("check-in current state failed log records = %d, want 1; logs = %s", len(failed), logs.String())
			}
			if failed[0]["level"] != "ERROR" {
				t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
			}
			if failed[0]["error"] != tc.err.Error() {
				t.Errorf("error log error = %v, want %q", failed[0]["error"], tc.err.Error())
			}
			if created := messageRecords(records, "check-in created"); len(created) != 0 {
				t.Errorf("check-in created log records = %d, want none; logs = %s", len(created), logs.String())
			}

			assertNoSecretLeaks(t, logs.String(),
				"wearing_underwear", "status-marker-xyz", testCheckInUserID.String(),
				testCheckInTokenMarker, testCheckInPasswordMarker)
		})
	}
}

func TestCurrentCheckInHandlerRemainingCooldown(t *testing.T) {
	t.Parallel()

	cooldown := time.Hour

	tests := []struct {
		name               string
		remaining          time.Duration
		wantSeconds        int64
		wantNextAllowedSet bool
	}{
		{name: "forty five seconds", remaining: 45 * time.Second, wantSeconds: 45, wantNextAllowedSet: true},
		{name: "sub-second rounds up to one", remaining: 500 * time.Millisecond, wantSeconds: 1, wantNextAllowedSet: true},
		{name: "exact one second", remaining: time.Second, wantSeconds: 1, wantNextAllowedSet: true},
		{name: "ninety seconds", remaining: 90 * time.Second, wantSeconds: 90, wantNextAllowedSet: true},
		{name: "zero means expired cooldown", remaining: 0, wantSeconds: 0, wantNextAllowedSet: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInLatest{latest: checkin.LatestState{
				CheckIn: checkin.CheckIn{
					ID:        testCheckInID,
					UserID:    testCheckInUserID,
					Status:    checkin.StatusNotWearingUnderwear,
					CreatedAt: testCheckInCreatedAt,
				},
				Remaining: tc.remaining,
			}}
			handler := newCurrentCheckInHandler(stub, cooldown, discardLogger())

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, currentCheckInPath, &testCheckInUserID))

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("response body is not valid JSON: %v; body = %s", err, response.Body.String())
			}

			wantKeys := map[string]bool{"id": true, "status": true, "created_at": true, "next_allowed_at": true, "remaining_seconds": true}
			if len(payload) != len(wantKeys) {
				t.Fatalf("response keys = %v, want exactly %v", payload, wantKeys)
			}
			if got, ok := payload["remaining_seconds"].(float64); !ok || int64(got) != tc.wantSeconds {
				t.Errorf("remaining_seconds = %v, want %d", payload["remaining_seconds"], tc.wantSeconds)
			}

			if tc.wantNextAllowedSet {
				rawNextAllowedAt, ok := payload["next_allowed_at"].(string)
				if !ok {
					t.Fatalf("next_allowed_at = %v, want string", payload["next_allowed_at"])
				}
				nextAllowedAt, err := time.Parse(time.RFC3339Nano, rawNextAllowedAt)
				if err != nil {
					t.Fatalf("next_allowed_at %q is not RFC3339Nano: %v", rawNextAllowedAt, err)
				}
				wantNextAllowedAt := testCheckInCreatedAt.Add(cooldown)
				if !nextAllowedAt.Equal(wantNextAllowedAt) {
					t.Errorf("next_allowed_at = %v, want %v", nextAllowedAt, wantNextAllowedAt)
				}
				if nextAllowedAt.Location() != time.UTC || !strings.HasSuffix(rawNextAllowedAt, "Z") {
					t.Errorf("next_allowed_at = %q, want UTC Z", rawNextAllowedAt)
				}
			} else {
				if value, ok := payload["next_allowed_at"]; !ok || value != nil {
					t.Errorf("next_allowed_at = %v (present %v), want null", value, ok)
				}
				if strings.Contains(response.Body.String(), "3600") {
					t.Errorf("response body leaks the cooldown value: %s", response.Body.String())
				}
			}

			if len(stub.cooldowns) != 1 || stub.cooldowns[0] != cooldown {
				t.Errorf("Latest cooldowns = %v, want [%v]", stub.cooldowns, cooldown)
			}
		})
	}
}

func TestCurrentCheckInHandlerRequiresUserFromContext(t *testing.T) {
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

			stub := &stubCheckInLatest{latest: checkin.LatestState{CheckIn: checkin.CheckIn{
				ID:        testCheckInID,
				UserID:    testCheckInUserID,
				Status:    checkin.StatusWearingUnderwear,
				CreatedAt: testCheckInCreatedAt,
			}}}
			var logs bytes.Buffer
			handler := newCurrentCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, currentCheckInPath, tc.userID))

			assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			if len(stub.calls) != 0 {
				t.Errorf("Latest calls = %d, want none", len(stub.calls))
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
		})
	}
}

func TestCurrentCheckInHandlerRejectsQueryParameters(t *testing.T) {
	t.Parallel()

	otherUserID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	tests := []struct {
		name      string
		rawQuery  string
		noLeakAny []string
	}{
		{name: "user_id", rawQuery: "user_id=" + otherUserID.String(), noLeakAny: []string{otherUserID.String()}},
		{name: "limit", rawQuery: "limit=1", noLeakAny: []string{"limit"}},
		{name: "cursor", rawQuery: "cursor=x", noLeakAny: []string{"cursor"}},
		{name: "unknown", rawQuery: "foo=bar", noLeakAny: []string{"foo", "bar"}},
		{name: "malformed", rawQuery: "%zz", noLeakAny: []string{"%zz"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInLatest{latest: checkin.LatestState{CheckIn: checkin.CheckIn{
				ID:        testCheckInID,
				UserID:    testCheckInUserID,
				Status:    checkin.StatusWearingUnderwear,
				CreatedAt: testCheckInCreatedAt,
			}}}
			var logs bytes.Buffer
			handler := newCurrentCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

			request := newReadRequest(http.MethodGet, currentCheckInPath, &testCheckInUserID)
			request.URL.RawQuery = tc.rawQuery
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			assertCheckInJSONError(t, response, http.StatusBadRequest, "invalid request")
			if len(stub.calls) != 0 {
				t.Errorf("Latest calls = %d, want none", len(stub.calls))
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
			assertNoSecretLeaks(t, response.Body.String(), tc.noLeakAny...)
			assertNoSecretLeaks(t, logs.String(), tc.noLeakAny...)
		})
	}

	t.Run("empty query is accepted", func(t *testing.T) {
		t.Parallel()

		stub := &stubCheckInLatest{latest: checkin.LatestState{CheckIn: checkin.CheckIn{
			ID:        testCheckInID,
			UserID:    testCheckInUserID,
			Status:    checkin.StatusWearingUnderwear,
			CreatedAt: testCheckInCreatedAt,
		}}}
		var logs bytes.Buffer
		handler := newCurrentCheckInHandler(stub, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, currentCheckInPath+"?", &testCheckInUserID))

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
		}
		if len(stub.calls) != 1 {
			t.Errorf("Latest calls = %d, want 1", len(stub.calls))
		}
	})
}

func TestCheckInCursorRoundTrip(t *testing.T) {
	t.Parallel()

	cursorID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	tests := []struct {
		name      string
		createdAt time.Time
	}{
		{
			name:      "with fractional seconds",
			createdAt: time.Date(2026, 12, 27, 10, 11, 12, 123456000, time.UTC),
		},
		{
			name:      "without fractional seconds",
			createdAt: time.Date(2026, 12, 27, 10, 11, 12, 0, time.UTC),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cursor := checkin.HistoryCursor{CreatedAt: tc.createdAt, ID: cursorID}
			encoded := encodeCheckInCursor(cursor)

			if encoded == "" {
				t.Fatal("encodeCheckInCursor() = empty string")
			}
			for _, r := range encoded {
				if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
					t.Errorf("encodeCheckInCursor() = %q, contains non-URL-safe or padding character %q", encoded, r)
				}
			}

			decoded, ok := decodeCheckInCursor(encoded)
			if !ok {
				t.Fatalf("decodeCheckInCursor(%q) ok = false, want true", encoded)
			}
			if !decoded.CreatedAt.Equal(tc.createdAt) {
				t.Errorf("decoded CreatedAt = %v, want %v", decoded.CreatedAt, tc.createdAt)
			}
			if decoded.CreatedAt.Location() != time.UTC {
				t.Errorf("decoded CreatedAt.Location() = %v, want time.UTC", decoded.CreatedAt.Location())
			}
			if decoded.ID != cursorID {
				t.Errorf("decoded ID = %v, want %v", decoded.ID, cursorID)
			}
			if again := encodeCheckInCursor(decoded); again != encoded {
				t.Errorf("re-encoded cursor = %q, want %q", again, encoded)
			}
		})
	}
}

func TestDecodeCheckInCursorRejectsInvalid(t *testing.T) {
	t.Parallel()

	b64 := func(raw string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(raw))
	}
	validRaw := "2026-12-27T10:11:12.123456Z|00000000-0000-4000-8000-000000000001"

	tests := []struct {
		name    string
		encoded string
	}{
		{name: "empty", encoded: ""},
		{name: "not a cursor", encoded: "not-a-cursor"},
		{name: "no separator", encoded: b64("2026-12-27T10:11:12.123456Z")},
		{name: "empty time", encoded: b64("|00000000-0000-4000-8000-000000000001")},
		{name: "empty id", encoded: b64("2026-12-27T10:11:12.123456Z|")},
		{name: "non-utc offset", encoded: b64("2026-12-27T10:11:12.123456+03:00|00000000-0000-4000-8000-000000000001")},
		{name: "space separator", encoded: b64("2026-12-27 10:11:12Z|00000000-0000-4000-8000-000000000001")},
		{name: "lowercase z", encoded: b64("2026-12-27T10:11:12z|00000000-0000-4000-8000-000000000001")},
		{name: "zero time", encoded: b64("0001-01-01T00:00:00Z|00000000-0000-4000-8000-000000000001")},
		{name: "nil uuid", encoded: b64("2026-12-27T10:11:12.123456Z|00000000-0000-0000-0000-000000000000")},
		{name: "uppercase hex uuid", encoded: b64("2026-12-27T10:11:12.123456Z|00000000-0000-4000-8000-00000000000A")},
		{name: "non-hyphenated uuid", encoded: b64("2026-12-27T10:11:12.123456Z|00000000000040008000000000000001")},
		{name: "not a uuid", encoded: b64("2026-12-27T10:11:12.123456Z|not-a-uuid")},
		{name: "extra separator", encoded: b64("2026-12-27T10:11:12.123456Z|00000000-0000-4000-8000-000000000001|extra")},
		{name: "padded base64", encoded: base64.URLEncoding.EncodeToString([]byte("2026-12-27T10:11:12.1234567Z|00000000-0000-4000-8000-000000000001"))},
		{name: "newline inside raw", encoded: b64("2026-12-27T10:11:12.123456Z\n|00000000-0000-4000-8000-000000000001")},
		{name: "trailing character", encoded: b64(validRaw) + "A"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cursor, ok := decodeCheckInCursor(tc.encoded)
			if ok {
				t.Fatalf("decodeCheckInCursor(%q) ok = true, cursor = %+v, want false", tc.encoded, cursor)
			}
		})
	}
}

func TestParseCheckInHistoryQuery(t *testing.T) {
	t.Parallel()

	cursor := checkin.HistoryCursor{
		CreatedAt: time.Date(2026, 12, 27, 10, 11, 12, 123456000, time.UTC),
		ID:        uuid.MustParse("00000000-0000-4000-8000-000000000001"),
	}
	validCursor := encodeCheckInCursor(cursor)
	zeroTimeCursor := base64.RawURLEncoding.EncodeToString([]byte("0001-01-01T00:00:00Z|00000000-0000-4000-8000-000000000001"))

	validTests := []struct {
		name       string
		rawQuery   string
		wantLimit  int
		wantCursor *checkin.HistoryCursor
	}{
		{name: "empty query", rawQuery: "", wantLimit: checkin.DefaultHistoryLimit},
		{name: "limit 1", rawQuery: "limit=1", wantLimit: 1},
		{name: "limit 100", rawQuery: "limit=100", wantLimit: 100},
		{name: "limit 25", rawQuery: "limit=25", wantLimit: 25},
		{name: "cursor only", rawQuery: "cursor=" + validCursor, wantLimit: checkin.DefaultHistoryLimit, wantCursor: &cursor},
		{name: "limit and cursor", rawQuery: "limit=5&cursor=" + validCursor, wantLimit: 5, wantCursor: &cursor},
	}

	for _, tc := range validTests {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			t.Parallel()

			limit, gotCursor, ok := parseCheckInHistoryQuery(tc.rawQuery)
			if !ok {
				t.Fatalf("parseCheckInHistoryQuery(%q) ok = false, want true", tc.rawQuery)
			}
			if limit != tc.wantLimit {
				t.Errorf("parseCheckInHistoryQuery(%q) limit = %d, want %d", tc.rawQuery, limit, tc.wantLimit)
			}
			if tc.wantCursor == nil {
				if gotCursor != nil {
					t.Errorf("parseCheckInHistoryQuery(%q) cursor = %+v, want nil", tc.rawQuery, *gotCursor)
				}
				return
			}
			if gotCursor == nil {
				t.Fatalf("parseCheckInHistoryQuery(%q) cursor = nil, want %+v", tc.rawQuery, *tc.wantCursor)
			}
			if gotCursor.ID != tc.wantCursor.ID || !gotCursor.CreatedAt.Equal(tc.wantCursor.CreatedAt) {
				t.Errorf("parseCheckInHistoryQuery(%q) cursor = %+v, want %+v", tc.rawQuery, *gotCursor, *tc.wantCursor)
			}
			if gotCursor.CreatedAt.Location() != time.UTC {
				t.Errorf("parseCheckInHistoryQuery(%q) cursor location = %v, want UTC", tc.rawQuery, gotCursor.CreatedAt.Location())
			}
		})
	}

	invalidQueries := []string{
		"limit=0",
		"limit=101",
		"limit=-1",
		"limit=+5",
		"limit=05",
		"limit=1.5",
		"limit=abc",
		"limit=",
		"limit=1&limit=2",
		"limit= 5",
		"limit=999999999999999999999",
		"cursor=",
		"cursor=bad",
		"cursor=" + zeroTimeCursor,
		"user_id=00000000-0000-4000-8000-000000000001",
		"offset=10",
		"page=1",
		"status=wearing_underwear",
		"cursor=" + validCursor + "&cursor=" + validCursor,
		"limit=1&user_id=x",
		"%zz",
	}

	for _, rawQuery := range invalidQueries {
		t.Run("invalid/"+rawQuery, func(t *testing.T) {
			t.Parallel()

			limit, gotCursor, ok := parseCheckInHistoryQuery(rawQuery)
			if ok {
				t.Fatalf("parseCheckInHistoryQuery(%q) ok = true (limit = %d, cursor = %+v), want false", rawQuery, limit, gotCursor)
			}
		})
	}
}

func TestParseHistoryLimit(t *testing.T) {
	t.Parallel()

	valid := []struct {
		raw  string
		want int
	}{
		{raw: "1", want: 1},
		{raw: "20", want: 20},
		{raw: "100", want: 100},
	}

	for _, tc := range valid {
		t.Run("valid/"+tc.raw, func(t *testing.T) {
			t.Parallel()

			got, ok := parseHistoryLimit(tc.raw)
			if !ok {
				t.Fatalf("parseHistoryLimit(%q) ok = false, want true", tc.raw)
			}
			if got != tc.want {
				t.Errorf("parseHistoryLimit(%q) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}

	invalid := []string{
		"", "0", "00", "05", "-1", "+5", " 5", "5 ", "1.0", "abc", "1e2", "1_0", "101", "999999999999999999999",
	}

	for _, raw := range invalid {
		t.Run("invalid/"+raw, func(t *testing.T) {
			t.Parallel()

			got, ok := parseHistoryLimit(raw)
			if ok {
				t.Fatalf("parseHistoryLimit(%q) = (%d, true), want false", raw, got)
			}
		})
	}
}

func TestCurrentCheckInRoute(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	t.Run("get without authorization is unauthorized", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, currentCheckInPath, nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	for _, method := range []string{http.MethodPut, http.MethodPost, http.MethodDelete} {
		t.Run(method+" method not allowed", func(t *testing.T) {
			t.Parallel()

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(method, currentCheckInPath, nil))

			if response.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusMethodNotAllowed, response.Body.String())
			}
			if allow := response.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) {
				t.Errorf("Allow header = %q, want GET", allow)
			}
			if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
				t.Errorf("Content-Type = %q, want plain text", got)
			}
		})
	}

	t.Run("unknown subroute", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, currentCheckInPath+"/unknown", nil))

		if response.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
		}
		if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
			t.Errorf("Content-Type = %q, want plain text", got)
		}
	})

	t.Run("health route remains reachable", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, healthPath, nil))

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
		}
	})
}

type stubCheckInLister struct {
	calls []checkin.ListCheckInsParams
	page  checkin.HistoryPage
	err   error
}

func (s *stubCheckInLister) ListByUser(_ context.Context, params checkin.ListCheckInsParams) (checkin.HistoryPage, error) {
	s.calls = append(s.calls, params)

	if s.err != nil {
		return checkin.HistoryPage{}, s.err
	}

	return s.page, nil
}

func TestCheckInHistoryHandlerSuccess(t *testing.T) {
	t.Parallel()

	itemA := checkin.CheckIn{
		ID:        testCheckInID,
		UserID:    testCheckInUserID,
		Status:    checkin.StatusWearingUnderwear,
		CreatedAt: testCheckInCreatedAt,
	}
	itemB := checkin.CheckIn{
		ID:        uuid.MustParse("0f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f62"),
		UserID:    testCheckInUserID,
		Status:    checkin.StatusNotWearingUnderwear,
		CreatedAt: testCheckInCreatedAt.Add(-time.Hour),
	}
	itemC := checkin.CheckIn{
		ID:        uuid.MustParse("0f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f63"),
		UserID:    testCheckInUserID,
		Status:    checkin.StatusWearingUnderwear,
		CreatedAt: testCheckInCreatedAt.Add(-2 * time.Hour),
	}
	nextCursor := checkin.HistoryCursor{
		CreatedAt: itemB.CreatedAt,
		ID:        itemB.ID,
	}

	tests := []struct {
		name       string
		page       checkin.HistoryPage
		wantItems  []checkin.CheckIn
		wantNext   bool
		wantCursor checkin.HistoryCursor
	}{
		{
			name:      "empty page",
			page:      checkin.HistoryPage{Items: []checkin.CheckIn{}},
			wantItems: []checkin.CheckIn{},
		},
		{
			name:      "one item",
			page:      checkin.HistoryPage{Items: []checkin.CheckIn{itemA}},
			wantItems: []checkin.CheckIn{itemA},
		},
		{
			name:      "several items",
			page:      checkin.HistoryPage{Items: []checkin.CheckIn{itemA, itemB, itemC}},
			wantItems: []checkin.CheckIn{itemA, itemB, itemC},
		},
		{
			name:       "page with next cursor",
			page:       checkin.HistoryPage{Items: []checkin.CheckIn{itemA, itemB}, NextCursor: &nextCursor},
			wantItems:  []checkin.CheckIn{itemA, itemB},
			wantNext:   true,
			wantCursor: nextCursor,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInLister{page: tc.page}
			var logs bytes.Buffer
			handler := newCheckInHistoryHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, meCheckInsPath, &testCheckInUserID))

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

			if len(payload) != 2 {
				t.Fatalf("response keys = %v, want exactly items and next_cursor", payload)
			}
			rawItems, ok := payload["items"]
			if !ok {
				t.Fatalf("response missing key items; body = %s", response.Body.String())
			}
			items, ok := rawItems.([]any)
			if !ok || items == nil {
				t.Fatalf("response items = %v, want JSON array", rawItems)
			}
			if !strings.Contains(response.Body.String(), `"items":[`) {
				t.Errorf("response body = %s, want items rendered as array", response.Body.String())
			}
			if len(items) != len(tc.wantItems) {
				t.Fatalf("response items length = %d, want %d", len(items), len(tc.wantItems))
			}
			for i, wantItem := range tc.wantItems {
				item, ok := items[i].(map[string]any)
				if !ok {
					t.Fatalf("items[%d] = %v, want object", i, items[i])
				}
				wantKeys := map[string]bool{"id": true, "status": true, "created_at": true}
				if len(item) != len(wantKeys) {
					t.Errorf("items[%d] keys = %v, want exactly %v", i, item, wantKeys)
				}
				if item["id"] != wantItem.ID.String() {
					t.Errorf("items[%d].id = %v, want %q", i, item["id"], wantItem.ID.String())
				}
				if item["status"] != string(wantItem.Status) {
					t.Errorf("items[%d].status = %v, want %q", i, item["status"], wantItem.Status)
				}
				rawCreatedAt, ok := item["created_at"].(string)
				if !ok {
					t.Fatalf("items[%d].created_at = %v, want string", i, item["created_at"])
				}
				createdAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
				if err != nil {
					t.Fatalf("items[%d].created_at %q is not RFC3339Nano: %v", i, rawCreatedAt, err)
				}
				if !createdAt.Equal(wantItem.CreatedAt) || createdAt.Location() != time.UTC {
					t.Errorf("items[%d].created_at = %v, want %v UTC", i, createdAt, wantItem.CreatedAt)
				}
				if !strings.HasSuffix(rawCreatedAt, "Z") {
					t.Errorf("items[%d].created_at = %q, want UTC Z suffix", i, rawCreatedAt)
				}
			}

			rawNext, present := payload["next_cursor"]
			if !present {
				t.Fatalf("response missing key next_cursor; body = %s", response.Body.String())
			}
			if !tc.wantNext {
				if rawNext != nil {
					t.Errorf("next_cursor = %v, want null", rawNext)
				}
			} else {
				nextString, ok := rawNext.(string)
				if !ok {
					t.Fatalf("next_cursor = %v, want string", rawNext)
				}
				decoded, ok := decodeCheckInCursor(nextString)
				if !ok {
					t.Fatalf("next_cursor %q does not decode", nextString)
				}
				if decoded.ID != tc.wantCursor.ID || !decoded.CreatedAt.Equal(tc.wantCursor.CreatedAt) {
					t.Errorf("decoded next_cursor = %+v, want %+v", decoded, tc.wantCursor)
				}

				secondStub := &stubCheckInLister{page: checkin.HistoryPage{Items: []checkin.CheckIn{}}}
				secondHandler := newCheckInHistoryHandler(secondStub, discardLogger())
				secondResponse := httptest.NewRecorder()
				secondHandler.ServeHTTP(secondResponse, newReadRequest(http.MethodGet, meCheckInsPath+"?cursor="+nextString, &testCheckInUserID))
				if secondResponse.Code != http.StatusOK {
					t.Fatalf("second page status = %d, want %d; body = %s", secondResponse.Code, http.StatusOK, secondResponse.Body.String())
				}
				if len(secondStub.calls) != 1 {
					t.Fatalf("second page ListByUser calls = %d, want 1", len(secondStub.calls))
				}
				if secondStub.calls[0].Cursor == nil {
					t.Fatal("second page cursor = nil, want decoded cursor")
				}
				if gotCursor := secondStub.calls[0].Cursor; gotCursor.ID != tc.wantCursor.ID || !gotCursor.CreatedAt.Equal(tc.wantCursor.CreatedAt) {
					t.Errorf("second page cursor = %+v, want %+v", *gotCursor, tc.wantCursor)
				}
			}

			if len(stub.calls) != 1 {
				t.Fatalf("ListByUser calls = %d, want 1", len(stub.calls))
			}
			if gotParams := stub.calls[0]; gotParams.UserID != testCheckInUserID || gotParams.Limit != checkin.DefaultHistoryLimit || gotParams.Cursor != nil {
				t.Errorf("ListByUser params = %+v, want user %v limit %d cursor nil", gotParams, testCheckInUserID, checkin.DefaultHistoryLimit)
			}

			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}

			assertNoSecretLeaks(t, response.Body.String(), "user_id", testCheckInUserID.String())
		})
	}
}

func TestCheckInHistoryHandlerQueryForwarding(t *testing.T) {
	t.Parallel()

	cursor := checkin.HistoryCursor{
		CreatedAt: time.Date(2026, 12, 27, 9, 0, 0, 123456000, time.UTC),
		ID:        uuid.MustParse("00000000-0000-4000-8000-000000000002"),
	}
	encodedCursor := encodeCheckInCursor(cursor)

	tests := []struct {
		name       string
		query      string
		wantLimit  int
		wantCursor *checkin.HistoryCursor
	}{
		{name: "empty query uses default limit", query: "", wantLimit: checkin.DefaultHistoryLimit},
		{name: "explicit limit", query: "limit=5", wantLimit: 5},
		{name: "limit and cursor", query: "limit=5&cursor=" + encodedCursor, wantLimit: 5, wantCursor: &cursor},
		{name: "minimum limit", query: "limit=1", wantLimit: 1},
		{name: "maximum limit", query: "limit=100", wantLimit: 100},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInLister{page: checkin.HistoryPage{Items: []checkin.CheckIn{}}}
			var logs bytes.Buffer
			handler := newCheckInHistoryHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			target := meCheckInsPath
			if tc.query != "" {
				target += "?" + tc.query
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, target, &testCheckInUserID))

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
			}
			if len(stub.calls) != 1 {
				t.Fatalf("ListByUser calls = %d, want 1", len(stub.calls))
			}
			gotParams := stub.calls[0]
			if gotParams.UserID != testCheckInUserID {
				t.Errorf("ListByUser UserID = %v, want %v", gotParams.UserID, testCheckInUserID)
			}
			if gotParams.Limit != tc.wantLimit {
				t.Errorf("ListByUser Limit = %d, want %d", gotParams.Limit, tc.wantLimit)
			}
			if tc.wantCursor == nil {
				if gotParams.Cursor != nil {
					t.Errorf("ListByUser Cursor = %+v, want nil", *gotParams.Cursor)
				}
				return
			}
			if gotParams.Cursor == nil {
				t.Fatalf("ListByUser Cursor = nil, want %+v", *tc.wantCursor)
			}
			if gotParams.Cursor.ID != tc.wantCursor.ID || !gotParams.Cursor.CreatedAt.Equal(tc.wantCursor.CreatedAt) {
				t.Errorf("ListByUser Cursor = %+v, want %+v", *gotParams.Cursor, *tc.wantCursor)
			}
			if gotParams.Cursor.CreatedAt.Location() != time.UTC {
				t.Errorf("ListByUser Cursor CreatedAt.Location() = %v, want UTC", gotParams.Cursor.CreatedAt.Location())
			}
		})
	}
}

func TestCheckInHistoryHandlerRejectsInvalidQuery(t *testing.T) {
	t.Parallel()

	otherUserID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	tests := []struct {
		name   string
		query  string
		noLeak []string
	}{
		{name: "zero limit", query: "limit=0", noLeak: []string{"limit"}},
		{name: "limit above maximum", query: "limit=101", noLeak: []string{"limit"}},
		{name: "non-numeric limit", query: "limit=abc", noLeak: []string{"abc"}},
		{name: "empty limit", query: "limit=", noLeak: nil},
		{name: "invalid cursor", query: "cursor=bad", noLeak: []string{"bad"}},
		{name: "user_id filter", query: "user_id=" + otherUserID.String(), noLeak: []string{otherUserID.String()}},
		{name: "offset parameter", query: "offset=1", noLeak: []string{"offset"}},
		{name: "repeated limit", query: "limit=1&limit=2", noLeak: []string{"limit"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInLister{page: checkin.HistoryPage{Items: []checkin.CheckIn{}}}
			var logs bytes.Buffer
			handler := newCheckInHistoryHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, meCheckInsPath+"?"+tc.query, &testCheckInUserID))

			assertCheckInJSONError(t, response, http.StatusBadRequest, "invalid request")
			if len(stub.calls) != 0 {
				t.Errorf("ListByUser calls = %d, want none", len(stub.calls))
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
			assertNoSecretLeaks(t, response.Body.String(), tc.noLeak...)
			assertNoSecretLeaks(t, logs.String(), tc.noLeak...)
		})
	}
}

func TestCheckInHistoryHandlerRequiresUserFromContext(t *testing.T) {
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

			stub := &stubCheckInLister{page: checkin.HistoryPage{Items: []checkin.CheckIn{}}}
			var logs bytes.Buffer
			handler := newCheckInHistoryHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, meCheckInsPath, tc.userID))

			assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			if len(stub.calls) != 0 {
				t.Errorf("ListByUser calls = %d, want none", len(stub.calls))
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
		})
	}
}

func TestCheckInHistoryHandlerRepositoryError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{name: "generic error", err: errors.New("generic failure marker")},
		{name: "deadline exceeded", err: fmt.Errorf("list check-ins: %w", context.DeadlineExceeded)},
		{name: "closed pool with db details", err: errors.New("closed pool: db-secret-marker host=127.0.0.1 db=postgres")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInLister{err: tc.err}
			var logs bytes.Buffer
			handler := newCheckInHistoryHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, meCheckInsPath, &testCheckInUserID))

			assertCheckInJSONError(t, response, http.StatusInternalServerError, "internal server error")
			if len(stub.calls) != 1 {
				t.Fatalf("ListByUser calls = %d, want 1", len(stub.calls))
			}
			if gotParams := stub.calls[0]; gotParams.UserID != testCheckInUserID || gotParams.Limit != checkin.DefaultHistoryLimit || gotParams.Cursor != nil {
				t.Errorf("ListByUser params = %+v, want user %v limit %d cursor nil", gotParams, testCheckInUserID, checkin.DefaultHistoryLimit)
			}

			assertNoSecretLeaks(t, response.Body.String(),
				"generic failure marker", "deadline", "closed pool", "db-secret-marker",
				"127.0.0.1", "postgres", "wearing_underwear", testCheckInUserID.String())

			records := decodeLogRecords(t, &logs)
			failed := messageRecords(records, "check-in history failed")
			if len(failed) != 1 {
				t.Fatalf("check-in history failed log records = %d, want 1; logs = %s", len(failed), logs.String())
			}
			if failed[0]["level"] != "ERROR" {
				t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
			}
			if failed[0]["error"] != tc.err.Error() {
				t.Errorf("error log error = %v, want %q", failed[0]["error"], tc.err.Error())
			}
			if created := messageRecords(records, "check-in created"); len(created) != 0 {
				t.Errorf("check-in created log records = %d, want none; logs = %s", len(created), logs.String())
			}

			assertNoSecretLeaks(t, logs.String(),
				"wearing_underwear", "status-marker-xyz", testCheckInUserID.String(),
				testCheckInTokenMarker, testCheckInPasswordMarker, "limit=5", "cursor=")
		})
	}
}

func TestCheckInHistoryHandlerRepositoryValidationError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{name: "invalid cursor", err: fmt.Errorf("list check-ins: %w", checkin.ErrInvalidCursor)},
		{name: "invalid limit", err: fmt.Errorf("list check-ins: %w", checkin.ErrInvalidLimit)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInLister{err: tc.err}
			var logs bytes.Buffer
			handler := newCheckInHistoryHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, meCheckInsPath, &testCheckInUserID))

			assertCheckInJSONError(t, response, http.StatusBadRequest, "invalid request")
			if len(stub.calls) != 1 {
				t.Errorf("ListByUser calls = %d, want 1", len(stub.calls))
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
			assertNoSecretLeaks(t, response.Body.String(), "list check-ins", "cursor", "limit")
		})
	}
}

func TestCheckInHistoryRoute(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	t.Run("get without authorization is unauthorized", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, meCheckInsPath, nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("authorization precedes query validation", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, meCheckInsPath+"?limit=abc", nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		t.Run(method+" method not allowed", func(t *testing.T) {
			t.Parallel()

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(method, meCheckInsPath, nil))

			if response.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusMethodNotAllowed, response.Body.String())
			}
			if allow := response.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) {
				t.Errorf("Allow header = %q, want GET", allow)
			}
			if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
				t.Errorf("Content-Type = %q, want plain text", got)
			}
		})
	}

	t.Run("unknown subroutes", func(t *testing.T) {
		t.Parallel()

		for _, target := range []string{meCheckInsPath + "/unknown", checkInsPath + "/unknown"} {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, target, nil))

			if response.Code != http.StatusNotFound {
				t.Fatalf("GET %s status = %d, want %d", target, response.Code, http.StatusNotFound)
			}
		}
	})

	t.Run("check-ins path stays post only", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, checkInsPath, nil))

		if response.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusMethodNotAllowed, response.Body.String())
		}
		allow := response.Header().Get("Allow")
		if !strings.Contains(allow, http.MethodPost) {
			t.Errorf("Allow header = %q, want POST", allow)
		}
		if strings.Contains(allow, http.MethodGet) {
			t.Errorf("Allow header = %q, must not contain GET", allow)
		}
	})

	t.Run("post check-ins without token still unauthorized", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newCheckInRequest(`{"status":"wearing_underwear"}`, "application/json", nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("health route remains reachable", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, healthPath, nil))

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
		}
	})
}
