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
	"strings"
	"testing"

	"github.com/google/uuid"

	"truscheck/internal/checkin"
	"truscheck/internal/config"
)

const (
	testStatsCityMarker     = "stats-city-marker"
	testStatsPasswordMarker = "stats-password-marker"
	testStatsTokenMarker    = "stats-token-marker"
)

var testStatsUserID = uuid.MustParse("6f1c1a4e-2f0e-4a7e-9c3a-1b2c3d4e5f60")

type stubCheckInStats struct {
	calls int
	stats checkin.Stats
	err   error
}

func (s *stubCheckInStats) Stats(context.Context) (checkin.Stats, error) {
	s.calls++

	return s.stats, s.err
}

func testStatsResult() checkin.Stats {
	return checkin.Stats{
		WearingUnderwearPercent:    73,
		NotWearingUnderwearPercent: 27,
		UsersWithCheckins:          1234,
		Cities: []checkin.CityStats{
			{
				City:                       "Москва",
				WearingUnderwearPercent:    73,
				NotWearingUnderwearPercent: 27,
				UsersWithCheckins:          1234,
			},
			{
				City:                       "Омск",
				WearingUnderwearPercent:    87,
				NotWearingUnderwearPercent: 13,
				UsersWithCheckins:          8,
			},
		},
	}
}

func TestStatsHandlerSuccess(t *testing.T) {
	t.Parallel()

	t.Run("country and cities", func(t *testing.T) {
		t.Parallel()

		stub := &stubCheckInStats{stats: testStatsResult()}
		var logs bytes.Buffer
		handler := newStatsHandler(stub, newTestLogger(slog.LevelInfo, &logs))

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, statsPath, &testStatsUserID))

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
		}
		if got := response.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want %q", got, "application/json")
		}
		if stub.calls != 1 {
			t.Errorf("Stats calls = %d, want 1", stub.calls)
		}
		if strings.TrimSpace(logs.String()) != "" {
			t.Errorf("logs = %q, want none", logs.String())
		}

		var payload map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response: %v; body = %s", err, response.Body.String())
		}
		assertJSONKeys(t, "response", payload,
			"wearing_underwear_percent", "not_wearing_underwear_percent", "users_with_checkins", "cities")
		assertJSONNumber(t, payload, "wearing_underwear_percent", 73)
		assertJSONNumber(t, payload, "not_wearing_underwear_percent", 27)
		assertJSONNumber(t, payload, "users_with_checkins", 1234)

		cities, ok := payload["cities"].([]any)
		if !ok {
			t.Fatalf("cities = %T, want array; body = %s", payload["cities"], response.Body.String())
		}
		if len(cities) != 2 {
			t.Fatalf("cities length = %d, want 2; body = %s", len(cities), response.Body.String())
		}

		wantCities := []struct {
			city                       string
			wearingUnderwearPercent    float64
			notWearingUnderwearPercent float64
			usersWithCheckins          float64
		}{
			{city: "Москва", wearingUnderwearPercent: 73, notWearingUnderwearPercent: 27, usersWithCheckins: 1234},
			{city: "Омск", wearingUnderwearPercent: 87, notWearingUnderwearPercent: 13, usersWithCheckins: 8},
		}
		for i, want := range wantCities {
			city, ok := cities[i].(map[string]any)
			if !ok {
				t.Fatalf("cities[%d] = %T, want object", i, cities[i])
			}
			assertJSONKeys(t, fmt.Sprintf("cities[%d]", i), city,
				"city", "wearing_underwear_percent", "not_wearing_underwear_percent", "users_with_checkins")
			if city["city"] != want.city {
				t.Errorf("cities[%d].city = %v, want %q", i, city["city"], want.city)
			}
			assertJSONNumber(t, city, "wearing_underwear_percent", want.wearingUnderwearPercent)
			assertJSONNumber(t, city, "not_wearing_underwear_percent", want.notWearingUnderwearPercent)
			assertJSONNumber(t, city, "users_with_checkins", want.usersWithCheckins)
		}
	})

	t.Run("empty cities is empty array", func(t *testing.T) {
		t.Parallel()

		stub := &stubCheckInStats{stats: checkin.Stats{Cities: nil}}
		var logs bytes.Buffer
		handler := newStatsHandler(stub, newTestLogger(slog.LevelInfo, &logs))

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, statsPath, &testStatsUserID))

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
		}
		if !strings.Contains(response.Body.String(), `"cities":[]`) {
			t.Errorf("body = %s, want raw empty cities array", response.Body.String())
		}

		var payload map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response: %v; body = %s", err, response.Body.String())
		}
		assertJSONKeys(t, "response", payload,
			"wearing_underwear_percent", "not_wearing_underwear_percent", "users_with_checkins", "cities")
		assertJSONNumber(t, payload, "wearing_underwear_percent", 0)
		assertJSONNumber(t, payload, "not_wearing_underwear_percent", 0)
		assertJSONNumber(t, payload, "users_with_checkins", 0)

		cities, ok := payload["cities"].([]any)
		if !ok {
			t.Fatalf("cities = %T, want array; body = %s", payload["cities"], response.Body.String())
		}
		if len(cities) != 0 {
			t.Errorf("cities length = %d, want 0", len(cities))
		}
		if stub.calls != 1 {
			t.Errorf("Stats calls = %d, want 1", stub.calls)
		}
		if strings.TrimSpace(logs.String()) != "" {
			t.Errorf("logs = %q, want none", logs.String())
		}
	})

	t.Run("empty query is accepted", func(t *testing.T) {
		t.Parallel()

		stub := &stubCheckInStats{stats: testStatsResult()}
		var logs bytes.Buffer
		handler := newStatsHandler(stub, newTestLogger(slog.LevelInfo, &logs))

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, statsPath+"?", &testStatsUserID))

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
		}
		if stub.calls != 1 {
			t.Errorf("Stats calls = %d, want 1", stub.calls)
		}
		if strings.TrimSpace(logs.String()) != "" {
			t.Errorf("logs = %q, want none", logs.String())
		}
	})
}

func TestStatsHandlerRequiresUserFromContext(t *testing.T) {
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

			stub := &stubCheckInStats{stats: testStatsResult()}
			var logs bytes.Buffer
			handler := newStatsHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, statsPath, tc.userID))

			assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			if stub.calls != 0 {
				t.Errorf("Stats calls = %d, want none", stub.calls)
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
		})
	}
}

func TestStatsHandlerRejectsQueryParameters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		rawQuery  string
		noLeakAny []string
	}{
		{name: "city", rawQuery: "city=Москва", noLeakAny: []string{"Москва", "city"}},
		{name: "period", rawQuery: "period=day", noLeakAny: []string{"period", "day"}},
		{name: "empty key", rawQuery: "=", noLeakAny: nil},
		{name: "two parameters", rawQuery: "a=1&b=2", noLeakAny: []string{"a=1", "b=2"}},
		{name: "repeated", rawQuery: "city=a&city=b", noLeakAny: []string{"city"}},
		{name: "malformed escape", rawQuery: "%zz", noLeakAny: []string{"%zz"}},
		{name: "semicolon", rawQuery: "foo=1;bar=2", noLeakAny: []string{"foo", "bar"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInStats{stats: testStatsResult()}
			var logs bytes.Buffer
			handler := newStatsHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			request := newReadRequest(http.MethodGet, statsPath, &testStatsUserID)
			request.URL.RawQuery = tc.rawQuery
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			assertCheckInJSONError(t, response, http.StatusBadRequest, "invalid request")
			if stub.calls != 0 {
				t.Errorf("Stats calls = %d, want none", stub.calls)
			}
			if strings.TrimSpace(logs.String()) != "" {
				t.Errorf("logs = %q, want none", logs.String())
			}
			assertNoSecretLeaks(t, response.Body.String(), tc.noLeakAny...)
			assertNoSecretLeaks(t, logs.String(), tc.noLeakAny...)
		})
	}
}

func TestStatsHandlerRepositoryError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		err          error
		noLeakInBody []string
	}{
		{
			name:         "generic error",
			err:          errors.New("generic failure marker"),
			noLeakInBody: []string{"generic failure marker"},
		},
		{
			name:         "deadline exceeded",
			err:          fmt.Errorf("check-in statistics: %w", context.DeadlineExceeded),
			noLeakInBody: []string{"deadline", "check-in statistics"},
		},
		{
			name:         "closed pool with db details",
			err:          errors.New("closed pool: db-secret-marker host=127.0.0.1 db=postgres"),
			noLeakInBody: []string{"closed pool", "db-secret-marker", "127.0.0.1", "postgres"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stub := &stubCheckInStats{
				stats: checkin.Stats{
					WearingUnderwearPercent:    73,
					NotWearingUnderwearPercent: 27,
					UsersWithCheckins:          1234,
					Cities: []checkin.CityStats{{
						City:                       testStatsCityMarker,
						WearingUnderwearPercent:    73,
						NotWearingUnderwearPercent: 27,
						UsersWithCheckins:          1234,
					}},
				},
				err: tc.err,
			}
			var logs bytes.Buffer
			handler := newStatsHandler(stub, newTestLogger(slog.LevelInfo, &logs))

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, statsPath, &testStatsUserID))

			assertCheckInJSONError(t, response, http.StatusInternalServerError, "internal server error")
			if stub.calls != 1 {
				t.Fatalf("Stats calls = %d, want 1", stub.calls)
			}

			assertNoSecretLeaks(t, response.Body.String(), tc.noLeakInBody...)
			assertNoSecretLeaks(t, response.Body.String(),
				testStatsCityMarker,
				testStatsUserID.String(),
				testStatsPasswordMarker,
				testStatsTokenMarker)

			records := decodeLogRecords(t, &logs)
			if len(records) != 1 {
				t.Fatalf("log records = %d, want 1; logs = %s", len(records), logs.String())
			}
			failed := messageRecords(records, "check-in statistics failed")
			if len(failed) != 1 {
				t.Fatalf("check-in statistics failed log records = %d, want 1; logs = %s", len(failed), logs.String())
			}
			if failed[0]["level"] != "ERROR" {
				t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
			}
			if failed[0]["error"] != tc.err.Error() {
				t.Errorf("error log error = %v, want %q", failed[0]["error"], tc.err.Error())
			}
			allowedKeys := map[string]bool{"time": true, "level": true, "msg": true, "error": true}
			for key := range failed[0] {
				if !allowedKeys[key] {
					t.Errorf("error log has unexpected attribute %q; logs = %s", key, logs.String())
				}
			}
			for key := range allowedKeys {
				if _, ok := failed[0][key]; !ok {
					t.Errorf("error log missing attribute %q; logs = %s", key, logs.String())
				}
			}

			assertNoSecretLeaks(t, logs.String(),
				testStatsCityMarker,
				testStatsUserID.String(),
				testStatsPasswordMarker,
				testStatsTokenMarker)
		})
	}
}

func TestStatsRouteAuthAndMethod(t *testing.T) {
	t.Parallel()

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	t.Run("get without authorization is unauthorized", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, statsPath, nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("authorization precedes query validation", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, statsPath+"?city=Москва", nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("head without authorization is unauthorized", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodHead, statsPath, nil))

		if response.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusUnauthorized, response.Body.String())
		}
	})

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method+" method not allowed", func(t *testing.T) {
			t.Parallel()

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(method, statsPath, nil))

			if response.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusMethodNotAllowed, response.Body.String())
			}
			if allow := response.Header().Get("Allow"); allow != "GET, HEAD" {
				t.Errorf("Allow header = %q, want %q", allow, "GET, HEAD")
			}
			if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
				t.Errorf("Content-Type = %q, want plain text", got)
			}
			if body := response.Body.String(); !strings.Contains(body, "Method Not Allowed") {
				t.Errorf("body = %q, want ServeMux plain-text method error", body)
			}
		})
	}

	for _, target := range []string{statsPath + "/unknown", statsPath + "/"} {
		t.Run("unknown subroute "+target, func(t *testing.T) {
			t.Parallel()

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newReadRequest(http.MethodGet, target, nil))

			if response.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusNotFound, response.Body.String())
			}
			if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
				t.Errorf("Content-Type = %q, want plain text", got)
			}
		})
	}

	t.Run("history route still requires authorization", func(t *testing.T) {
		t.Parallel()

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, newReadRequest(http.MethodGet, meCheckInsPath, nil))

		assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
	})
}

func assertJSONKeys(t *testing.T, label string, payload map[string]any, wantKeys ...string) {
	t.Helper()

	if len(payload) != len(wantKeys) {
		t.Errorf("%s keys = %d, want %d (%v); payload = %v", label, len(payload), len(wantKeys), wantKeys, payload)
	}
	for _, key := range wantKeys {
		if _, ok := payload[key]; !ok {
			t.Errorf("%s missing key %q; payload = %v", label, key, payload)
		}
	}
}

func assertJSONNumber(t *testing.T, payload map[string]any, key string, want float64) {
	t.Helper()

	got, ok := payload[key].(float64)
	if !ok {
		t.Errorf("%s = %T, want number %v; payload = %v", key, payload[key], want, payload)
		return
	}
	if got != want {
		t.Errorf("%s = %v, want %v", key, got, want)
	}
}
