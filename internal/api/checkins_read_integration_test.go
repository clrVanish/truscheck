package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"truscheck/internal/auth"
	"truscheck/internal/checkin"
	"truscheck/internal/db/dbtest"
	"truscheck/internal/session"
)

func newCheckInReadIntegrationRequest(method, target, token string) *http.Request {
	request := httptest.NewRequest(method, target, nil)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return request
}

func decodeCurrentCheckInResponse(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()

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

	return payload
}

func decodeCheckInHistoryResponse(t *testing.T, response *httptest.ResponseRecorder) ([]map[string]any, *string) {
	t.Helper()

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
	arrayItems, ok := rawItems.([]any)
	if !ok || arrayItems == nil {
		t.Fatalf("response items = %v, want JSON array", rawItems)
	}

	rawNext, present := payload["next_cursor"]
	if !present {
		t.Fatalf("response missing key next_cursor; body = %s", response.Body.String())
	}

	var nextCursor *string
	if rawNext != nil {
		next, ok := rawNext.(string)
		if !ok {
			t.Fatalf("next_cursor = %v, want string or null", rawNext)
		}
		nextCursor = &next
	}

	items := make([]map[string]any, 0, len(arrayItems))
	for i, rawItem := range arrayItems {
		item, ok := rawItem.(map[string]any)
		if !ok {
			t.Fatalf("items[%d] = %v, want object", i, rawItem)
		}
		if len(item) != 3 {
			t.Errorf("items[%d] keys = %v, want exactly id, status, created_at", i, item)
		}
		if _, ok := item["id"].(string); !ok {
			t.Errorf("items[%d].id = %v, want string", i, item["id"])
		}
		if _, ok := item["status"].(string); !ok {
			t.Errorf("items[%d].status = %v, want string", i, item["status"])
		}
		rawCreatedAt, ok := item["created_at"].(string)
		if !ok {
			t.Fatalf("items[%d].created_at = %v, want string", i, item["created_at"])
		}
		createdAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
		if err != nil {
			t.Fatalf("items[%d].created_at %q is not RFC3339Nano: %v", i, rawCreatedAt, err)
		}
		if createdAt.Location() != time.UTC {
			t.Errorf("items[%d].created_at location = %v, want UTC", i, createdAt.Location())
		}
		if !strings.HasSuffix(rawCreatedAt, "Z") {
			t.Errorf("items[%d].created_at = %q, want UTC Z suffix", i, rawCreatedAt)
		}
		items = append(items, item)
	}

	return items, nextCursor
}

func TestCheckInsReadIntegrationEmptyState(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const (
		username    = "read_empty_user"
		rawPassword = "  ReadEmptyP4ss  "
		passMark    = "ReadEmptyP4ss"
	)

	registerLoginTestUser(t, handler, username, rawPassword)
	token := loginIntegrationToken(t, handler, username, rawPassword)

	currentResponse := httptest.NewRecorder()
	handler.ServeHTTP(currentResponse, newCheckInReadIntegrationRequest(http.MethodGet, currentCheckInPath, token))
	currentPayload := decodeCurrentCheckInResponse(t, currentResponse)
	for _, key := range []string{"id", "status", "created_at", "next_allowed_at"} {
		value, ok := currentPayload[key]
		if !ok || value != nil {
			t.Errorf("current %s = %v (present %v), want null", key, value, ok)
		}
	}
	if got, ok := currentPayload["remaining_seconds"].(float64); !ok || got != 0 {
		t.Errorf("current remaining_seconds = %v, want 0", currentPayload["remaining_seconds"])
	}

	historyResponse := httptest.NewRecorder()
	handler.ServeHTTP(historyResponse, newCheckInReadIntegrationRequest(http.MethodGet, meCheckInsPath, token))
	historyBody := historyResponse.Body.String()
	items, nextCursor := decodeCheckInHistoryResponse(t, historyResponse)
	if len(items) != 0 {
		t.Errorf("history items = %d, want 0", len(items))
	}
	if nextCursor != nil {
		t.Errorf("history next_cursor = %q, want null", *nextCursor)
	}
	if !strings.Contains(historyBody, `"items":[]`) {
		t.Errorf("history body = %s, want items rendered as []", historyBody)
	}

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 0 {
		t.Errorf("check_ins row count = %d, want 0", got)
	}

	records := decodeLogRecords(t, &logs)
	for _, msg := range []string{"check-in created", "check-in current state failed", "check-in history failed"} {
		if found := messageRecords(records, msg); len(found) != 0 {
			t.Errorf("%s log records = %d, want none; logs = %s", msg, len(found), logs.String())
		}
	}

	tokenHash := auth.HashToken(token)
	assertNoSecretLeaks(t, currentResponse.Body.String(), token, tokenHash, rawPassword, passMark, username, "user_id")
	assertNoSecretLeaks(t, historyResponse.Body.String(), token, tokenHash, rawPassword, passMark, username, "user_id")
	assertNoSecretLeaks(t, logs.String(), token, tokenHash, rawPassword, passMark, username)
}

func TestCheckInsReadIntegrationCurrentReturnsLatest(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const rawPassword = "  ReadLatestP4ss  "
	userID := registerLoginTestUser(t, handler, "read_latest_user", rawPassword)
	token := loginIntegrationToken(t, handler, "read_latest_user", rawPassword)

	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	decodeCheckInCreatedResponse(t, firstResponse)

	if err := dbtest.SetUserCheckInsAge(ctx, db, userID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins before second create: %v", err)
	}

	secondResponse := httptest.NewRecorder()
	handler.ServeHTTP(secondResponse, newCheckInIntegrationRequest(token, `{"status":"not_wearing_underwear"}`))
	second := decodeCheckInCreatedResponse(t, secondResponse)

	type checkInRowSnapshot struct {
		userID    string
		status    string
		createdAt time.Time
	}
	snapshotRows := func() map[string]checkInRowSnapshot {
		t.Helper()

		rows, err := db.QueryContext(ctx, "SELECT id::text, user_id::text, status, created_at FROM check_ins")
		if err != nil {
			t.Fatalf("query check_ins rows: %v", err)
		}
		defer rows.Close()

		got := map[string]checkInRowSnapshot{}
		for rows.Next() {
			var (
				id  string
				row checkInRowSnapshot
			)
			if err := rows.Scan(&id, &row.userID, &row.status, &row.createdAt); err != nil {
				t.Fatalf("scan check_ins row: %v", err)
			}
			got[id] = row
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterate check_ins rows: %v", err)
		}

		return got
	}
	assertSnapshotUnchanged := func(before map[string]checkInRowSnapshot, step string) {
		t.Helper()

		after := snapshotRows()
		if len(after) != len(before) {
			t.Errorf("check_ins row count changed %s: got %d, want %d", step, len(after), len(before))
			return
		}
		for id, want := range before {
			got, ok := after[id]
			if !ok {
				t.Errorf("check_ins row %s missing %s", id, step)
				continue
			}
			if got != want {
				t.Errorf("check_ins row %s changed %s: got %+v, want %+v", id, step, got, want)
			}
		}
	}

	rowsBefore := snapshotRows()
	countBefore := dbtest.CountCheckInsRows(t, ctx, db)
	logLenBefore := logs.Len()

	currentResponse := httptest.NewRecorder()
	handler.ServeHTTP(currentResponse, newCheckInReadIntegrationRequest(http.MethodGet, currentCheckInPath, token))
	currentPayload := decodeCurrentCheckInResponse(t, currentResponse)

	if currentPayload["id"] != second.id.String() {
		t.Errorf("current id = %v, want latest %q", currentPayload["id"], second.id.String())
	}
	if currentPayload["status"] != "not_wearing_underwear" {
		t.Errorf("current status = %v, want %q", currentPayload["status"], "not_wearing_underwear")
	}
	rawCreatedAt, ok := currentPayload["created_at"].(string)
	if !ok {
		t.Fatalf("current created_at = %v, want string", currentPayload["created_at"])
	}
	createdAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
	if err != nil {
		t.Fatalf("current created_at %q is not RFC3339Nano: %v", rawCreatedAt, err)
	}
	if !createdAt.Equal(second.createdAt) {
		t.Errorf("current created_at = %v, want %v", createdAt, second.createdAt)
	}
	if !strings.HasSuffix(rawCreatedAt, "Z") {
		t.Errorf("current created_at = %q, want UTC Z suffix", rawCreatedAt)
	}

	historyResponse := httptest.NewRecorder()
	handler.ServeHTTP(historyResponse, newCheckInReadIntegrationRequest(http.MethodGet, meCheckInsPath, token))
	items, nextCursor := decodeCheckInHistoryResponse(t, historyResponse)
	if len(items) != 2 {
		t.Fatalf("history items = %d, want 2", len(items))
	}
	if items[0]["id"] != second.id.String() {
		t.Errorf("history first item id = %v, want latest %q", items[0]["id"], second.id.String())
	}
	if nextCursor != nil {
		t.Errorf("history next_cursor = %q, want null", *nextCursor)
	}

	assertSnapshotUnchanged(rowsBefore, "after reads")
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != countBefore {
		t.Errorf("check_ins row count after reads = %d, want %d", got, countBefore)
	}

	if logs.Len() != logLenBefore {
		t.Errorf("reads produced %d additional log bytes, want none; logs = %s", logs.Len()-logLenBefore, logs.String())
	}
	records := decodeLogRecords(t, &logs)
	if created := messageRecords(records, "check-in created"); len(created) != 2 {
		t.Errorf("check-in created log records = %d, want 2 (one per POST); logs = %s", len(created), logs.String())
	}
	for _, msg := range []string{"check-in current state failed", "check-in history failed"} {
		if found := messageRecords(records, msg); len(found) != 0 {
			t.Errorf("%s log records = %d, want none; logs = %s", msg, len(found), logs.String())
		}
	}

	assertNoSecretLeaks(t, currentResponse.Body.String(), token, auth.HashToken(token), rawPassword, `"wearing_underwear"`, userID.String(), "user_id")
	assertNoSecretLeaks(t, historyResponse.Body.String(), token, auth.HashToken(token), rawPassword, "user_id")
	assertNoSecretLeaks(t, logs.String(), token, auth.HashToken(token), rawPassword)
}

func TestCheckInsReadIntegrationCurrentRemainingCooldown(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, time.Hour, newTestLogger(slog.LevelInfo, &logs))

	const rawPassword = "  ReadCooldownP4ss  "
	userID := registerLoginTestUser(t, handler, "read_cooldown_user", rawPassword)
	token := loginIntegrationToken(t, handler, "read_cooldown_user", rawPassword)

	createResponse := httptest.NewRecorder()
	handler.ServeHTTP(createResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	created := decodeCheckInCreatedResponse(t, createResponse)

	currentResponse := httptest.NewRecorder()
	handler.ServeHTTP(currentResponse, newCheckInReadIntegrationRequest(http.MethodGet, currentCheckInPath, token))
	currentPayload := decodeCurrentCheckInResponse(t, currentResponse)

	if currentPayload["id"] != created.id.String() {
		t.Errorf("current id = %v, want %q", currentPayload["id"], created.id.String())
	}

	rawNextAllowedAt, ok := currentPayload["next_allowed_at"].(string)
	if !ok {
		t.Fatalf("next_allowed_at = %v, want string", currentPayload["next_allowed_at"])
	}
	nextAllowedAt, err := time.Parse(time.RFC3339Nano, rawNextAllowedAt)
	if err != nil {
		t.Fatalf("next_allowed_at %q is not RFC3339Nano: %v", rawNextAllowedAt, err)
	}
	wantNextAllowedAt := created.createdAt.Add(time.Hour)
	if !nextAllowedAt.Equal(wantNextAllowedAt) {
		t.Errorf("next_allowed_at = %v, want %v", nextAllowedAt, wantNextAllowedAt)
	}
	if nextAllowedAt.Location() != time.UTC || !strings.HasSuffix(rawNextAllowedAt, "Z") {
		t.Errorf("next_allowed_at = %q, want UTC Z", rawNextAllowedAt)
	}

	rawRemaining, ok := currentPayload["remaining_seconds"].(float64)
	if !ok {
		t.Fatalf("remaining_seconds = %v, want number", currentPayload["remaining_seconds"])
	}
	remaining := int64(rawRemaining)
	maxRemaining := int64(time.Hour / time.Second)
	if remaining < 1 || remaining > maxRemaining {
		t.Errorf("remaining_seconds = %d, want between 1 and %d", remaining, maxRemaining)
	}

	repeatResponse := httptest.NewRecorder()
	handler.ServeHTTP(repeatResponse, newCheckInIntegrationRequest(token, `{"status":"not_wearing_underwear"}`))
	if repeatResponse.Code != http.StatusTooManyRequests {
		t.Fatalf("repeat create status = %d, want %d; body = %s", repeatResponse.Code, http.StatusTooManyRequests, repeatResponse.Body.String())
	}
	retryAfter := int64(parseRetryAfterSeconds(t, repeatResponse))
	diff := remaining - retryAfter
	if diff < 0 {
		diff = -diff
	}
	if diff > 1 {
		t.Errorf("remaining_seconds (%d) and Retry-After (%d) differ by more than one second", remaining, retryAfter)
	}
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 1 {
		t.Errorf("check_ins row count after rejected repeat = %d, want 1", got)
	}

	if err := dbtest.SetUserCheckInsAge(ctx, db, userID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins: %v", err)
	}

	expiredResponse := httptest.NewRecorder()
	handler.ServeHTTP(expiredResponse, newCheckInReadIntegrationRequest(http.MethodGet, currentCheckInPath, token))
	expiredPayload := decodeCurrentCheckInResponse(t, expiredResponse)

	if expiredPayload["id"] != created.id.String() {
		t.Errorf("expired current id = %v, want %q", expiredPayload["id"], created.id.String())
	}
	if value, ok := expiredPayload["next_allowed_at"]; !ok || value != nil {
		t.Errorf("expired next_allowed_at = %v (present %v), want null", value, ok)
	}
	if got, ok := expiredPayload["remaining_seconds"].(float64); !ok || got != 0 {
		t.Errorf("expired remaining_seconds = %v, want 0", expiredPayload["remaining_seconds"])
	}

	nextCreateResponse := httptest.NewRecorder()
	handler.ServeHTTP(nextCreateResponse, newCheckInIntegrationRequest(token, `{"status":"not_wearing_underwear"}`))
	if nextCreateResponse.Code != http.StatusCreated {
		t.Fatalf("create after cooldown status = %d, want %d; body = %s", nextCreateResponse.Code, http.StatusCreated, nextCreateResponse.Body.String())
	}
	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 2 {
		t.Errorf("check_ins row count after cooldown = %d, want 2", got)
	}

	assertNoSecretLeaks(t, currentResponse.Body.String(), token, auth.HashToken(token), rawPassword, "user_id")
	assertNoSecretLeaks(t, expiredResponse.Body.String(), token, auth.HashToken(token), rawPassword, "user_id")
}

func TestCheckInsReadIntegrationHistoryOrderAndPagination(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	handler := NewHandler(pool, testCheckInCooldown, discardLogger())

	const rawPassword = "  ReadHistP4ss  "
	userID := registerLoginTestUser(t, handler, "read_history_user", rawPassword)
	token := loginIntegrationToken(t, handler, "read_history_user", rawPassword)

	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, newCheckInIntegrationRequest(token, `{"status":"wearing_underwear"}`))
	first := decodeCheckInCreatedResponse(t, firstResponse)

	if err := dbtest.SetUserCheckInsAge(ctx, db, userID, 2*time.Hour); err != nil {
		t.Fatalf("age check-ins before second create: %v", err)
	}

	secondResponse := httptest.NewRecorder()
	handler.ServeHTTP(secondResponse, newCheckInIntegrationRequest(token, `{"status":"not_wearing_underwear"}`))
	second := decodeCheckInCreatedResponse(t, secondResponse)

	base := time.Now().UTC().Add(-30 * 24 * time.Hour).Truncate(time.Microsecond)
	oldManualID := uuid.MustParse("aaaaaaaa-0000-4000-8000-000000000001")
	newManualID := uuid.MustParse("aaaaaaaa-0000-4000-8000-000000000002")
	tieLowID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	tieMidID := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	tieHighID := uuid.MustParse("00000000-0000-4000-8000-000000000003")

	manualRows := []struct {
		id        uuid.UUID
		status    checkin.Status
		createdAt time.Time
	}{
		{id: oldManualID, status: checkin.StatusWearingUnderwear, createdAt: base.Add(-time.Hour)},
		{id: newManualID, status: checkin.StatusNotWearingUnderwear, createdAt: base.Add(time.Hour)},
		{id: tieLowID, status: checkin.StatusWearingUnderwear, createdAt: base},
		{id: tieMidID, status: checkin.StatusNotWearingUnderwear, createdAt: base},
		{id: tieHighID, status: checkin.StatusWearingUnderwear, createdAt: base},
	}
	for _, row := range manualRows {
		if err := dbtest.InsertCheckInRowAt(ctx, db, row.id, userID, row.status, row.createdAt); err != nil {
			t.Fatalf("insert manual check-in %s: %v", row.id, err)
		}
	}

	wantOrder := []string{
		second.id.String(),
		first.id.String(),
		newManualID.String(),
		tieHighID.String(),
		tieMidID.String(),
		tieLowID.String(),
		oldManualID.String(),
	}

	walk := func(limit int) (ids []string, firstPageIDs []string, firstNext string) {
		t.Helper()

		cursor := ""
		for pages := 0; ; pages++ {
			if pages > 20 {
				t.Fatalf("history walk with limit=%d did not terminate", limit)
			}

			target := fmt.Sprintf("%s?limit=%d", meCheckInsPath, limit)
			if cursor != "" {
				target += "&cursor=" + cursor
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newCheckInReadIntegrationRequest(http.MethodGet, target, token))
			items, nextCursor := decodeCheckInHistoryResponse(t, response)

			if len(items) > limit {
				t.Fatalf("history page limit=%d returned %d items", limit, len(items))
			}

			for _, item := range items {
				id, _ := item["id"].(string)
				ids = append(ids, id)
				if pages == 0 {
					firstPageIDs = append(firstPageIDs, id)
				}
			}

			if nextCursor == nil {
				return ids, firstPageIDs, firstNext
			}
			if pages == 0 {
				firstNext = *nextCursor
			}
			cursor = *nextCursor
		}
	}

	for _, limit := range []int{1, 2} {
		ids, _, _ := walk(limit)
		if strings.Join(ids, ",") != strings.Join(wantOrder, ",") {
			t.Errorf("history walk limit=%d ids = %v, want %v", limit, ids, wantOrder)
		}
	}

	ids, singlePageIDs, singlePageNext := walk(checkin.MaxHistoryLimit)
	if strings.Join(ids, ",") != strings.Join(wantOrder, ",") {
		t.Errorf("history limit=%d ids = %v, want %v", checkin.MaxHistoryLimit, ids, wantOrder)
	}
	if singlePageNext != "" {
		t.Errorf("history limit=%d next_cursor = %q, want empty on single page", checkin.MaxHistoryLimit, singlePageNext)
	}
	if len(singlePageIDs) != len(wantOrder) {
		t.Errorf("history limit=%d single page items = %d, want %d", checkin.MaxHistoryLimit, len(singlePageIDs), len(wantOrder))
	}

	firstPage := httptest.NewRecorder()
	handler.ServeHTTP(firstPage, newCheckInReadIntegrationRequest(http.MethodGet, meCheckInsPath+"?limit=2", token))
	firstItems, firstNextCursor := decodeCheckInHistoryResponse(t, firstPage)
	if firstNextCursor == nil {
		t.Fatal("first page of two returns next_cursor = null, want cursor")
	}
	repeatedPage := httptest.NewRecorder()
	handler.ServeHTTP(repeatedPage, newCheckInReadIntegrationRequest(http.MethodGet, meCheckInsPath+"?limit=2", token))
	repeatedItems, repeatedNextCursor := decodeCheckInHistoryResponse(t, repeatedPage)
	if repeatedNextCursor == nil || *repeatedNextCursor != *firstNextCursor {
		t.Errorf("repeated first page next_cursor = %v, want %q", repeatedNextCursor, *firstNextCursor)
	}
	if len(firstItems) != len(repeatedItems) || len(firstItems) != 2 {
		t.Fatalf("first page items = %d, repeated = %d, want 2", len(firstItems), len(repeatedItems))
	}
	for i := range firstItems {
		if firstItems[i]["id"] != repeatedItems[i]["id"] {
			t.Errorf("first page item %d id = %v, repeated = %v, want equal", i, firstItems[i]["id"], repeatedItems[i]["id"])
		}
	}

	rawCreatedAt, ok := firstItems[0]["created_at"].(string)
	if !ok {
		t.Fatalf("first page first item created_at = %v, want string", firstItems[0]["created_at"])
	}
	createdAt, err := time.Parse(time.RFC3339Nano, rawCreatedAt)
	if err != nil {
		t.Fatalf("first page first item created_at %q is not RFC3339Nano: %v", rawCreatedAt, err)
	}
	if !createdAt.Equal(second.createdAt) {
		t.Errorf("first page first item created_at = %v, want latest %v", createdAt, second.createdAt)
	}
}

func TestCheckInsReadIntegrationUserIsolation(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	handler := NewHandler(pool, testCheckInCooldown, discardLogger())

	const (
		usernameA    = "read_iso_user_a"
		rawPasswordA = "  ReadIsoP4ssA  "
		usernameB    = "read_iso_user_b"
		rawPasswordB = "  ReadIsoP4ssB  "
	)

	userAID := registerLoginTestUser(t, handler, usernameA, rawPasswordA)
	tokenA := loginIntegrationToken(t, handler, usernameA, rawPasswordA)
	userBID := registerLoginTestUser(t, handler, usernameB, rawPasswordB)
	tokenB := loginIntegrationToken(t, handler, usernameB, rawPasswordB)

	responseA := httptest.NewRecorder()
	handler.ServeHTTP(responseA, newCheckInIntegrationRequest(tokenA, `{"status":"wearing_underwear"}`))
	checkInA := decodeCheckInCreatedResponse(t, responseA)

	if err := dbtest.SetUserCheckInsAge(ctx, db, userAID, 2*time.Hour); err != nil {
		t.Fatalf("age user A check-ins: %v", err)
	}

	responseB := httptest.NewRecorder()
	handler.ServeHTTP(responseB, newCheckInIntegrationRequest(tokenB, `{"status":"not_wearing_underwear"}`))
	checkInB := decodeCheckInCreatedResponse(t, responseB)

	currentA := httptest.NewRecorder()
	handler.ServeHTTP(currentA, newCheckInReadIntegrationRequest(http.MethodGet, currentCheckInPath, tokenA))
	currentAPayload := decodeCurrentCheckInResponse(t, currentA)
	if currentAPayload["id"] != checkInA.id.String() {
		t.Errorf("user A current id = %v, want %q", currentAPayload["id"], checkInA.id.String())
	}
	if currentAPayload["status"] != "wearing_underwear" {
		t.Errorf("user A current status = %v, want %q", currentAPayload["status"], "wearing_underwear")
	}

	historyA := httptest.NewRecorder()
	handler.ServeHTTP(historyA, newCheckInReadIntegrationRequest(http.MethodGet, meCheckInsPath, tokenA))
	itemsA, nextCursorA := decodeCheckInHistoryResponse(t, historyA)
	if len(itemsA) != 1 {
		t.Fatalf("user A history items = %d, want 1", len(itemsA))
	}
	if itemsA[0]["id"] != checkInA.id.String() {
		t.Errorf("user A history item id = %v, want %q", itemsA[0]["id"], checkInA.id.String())
	}
	if nextCursorA != nil {
		t.Errorf("user A history next_cursor = %q, want null", *nextCursorA)
	}

	currentB := httptest.NewRecorder()
	handler.ServeHTTP(currentB, newCheckInReadIntegrationRequest(http.MethodGet, currentCheckInPath, tokenB))
	currentBPayload := decodeCurrentCheckInResponse(t, currentB)
	if currentBPayload["id"] != checkInB.id.String() {
		t.Errorf("user B current id = %v, want %q", currentBPayload["id"], checkInB.id.String())
	}

	historyB := httptest.NewRecorder()
	handler.ServeHTTP(historyB, newCheckInReadIntegrationRequest(http.MethodGet, meCheckInsPath, tokenB))
	itemsB, nextCursorB := decodeCheckInHistoryResponse(t, historyB)
	if len(itemsB) != 1 {
		t.Fatalf("user B history items = %d, want 1", len(itemsB))
	}
	if itemsB[0]["id"] != checkInB.id.String() {
		t.Errorf("user B history item id = %v, want %q", itemsB[0]["id"], checkInB.id.String())
	}
	if nextCursorB != nil {
		t.Errorf("user B history next_cursor = %q, want null", *nextCursorB)
	}

	foreignHistory := httptest.NewRecorder()
	handler.ServeHTTP(foreignHistory, newCheckInReadIntegrationRequest(http.MethodGet, meCheckInsPath+"?user_id="+userBID.String(), tokenA))
	assertCheckInJSONError(t, foreignHistory, http.StatusBadRequest, "invalid request")

	foreignCurrent := httptest.NewRecorder()
	handler.ServeHTTP(foreignCurrent, newCheckInReadIntegrationRequest(http.MethodGet, currentCheckInPath+"?user_id="+userBID.String(), tokenA))
	assertCheckInJSONError(t, foreignCurrent, http.StatusBadRequest, "invalid request")

	assertNoSecretLeaks(t, currentA.Body.String(), checkInB.id.String(), "not_wearing_underwear", userBID.String(), tokenB)
	assertNoSecretLeaks(t, historyA.Body.String(), checkInB.id.String(), "not_wearing_underwear", userBID.String(), tokenB)
	assertNoSecretLeaks(t, currentB.Body.String(), checkInA.id.String(), userAID.String(), tokenA)
	assertNoSecretLeaks(t, historyB.Body.String(), checkInA.id.String(), userAID.String(), tokenA)
}

func TestCheckInsReadIntegrationRequiresAuth(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const rawPassword = "  ReadAuthP4ss  "
	userID := registerLoginTestUser(t, handler, "read_auth_user", rawPassword)

	unknownToken, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}

	expiredToken, err := auth.GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken() error = %v", err)
	}
	if err := dbtest.InsertSessionRow(ctx, db, userID.String(), auth.HashToken(expiredToken), time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("insert expired session: %v", err)
	}

	tests := []struct {
		name    string
		request func(target string) *http.Request
	}{
		{
			name: "missing authorization header",
			request: func(target string) *http.Request {
				return newCheckInReadIntegrationRequest(http.MethodGet, target, "")
			},
		},
		{
			name: "malformed bearer header",
			request: func(target string) *http.Request {
				request := httptest.NewRequest(http.MethodGet, target, nil)
				request.Header.Set("Authorization", "Bearer")
				return request
			},
		},
		{
			name: "basic authorization",
			request: func(target string) *http.Request {
				request := httptest.NewRequest(http.MethodGet, target, nil)
				request.Header.Set("Authorization", "Basic abc")
				return request
			},
		},
		{
			name: "unknown token",
			request: func(target string) *http.Request {
				return newCheckInReadIntegrationRequest(http.MethodGet, target, unknownToken)
			},
		},
		{
			name: "expired token",
			request: func(target string) *http.Request {
				return newCheckInReadIntegrationRequest(http.MethodGet, target, expiredToken)
			},
		},
	}

	for _, target := range []string{currentCheckInPath, meCheckInsPath} {
		for _, tc := range tests {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, tc.request(target))

				assertCheckInJSONError(t, response, http.StatusUnauthorized, "unauthorized")
			})
		}
	}

	if got := dbtest.CountCheckInsRows(t, ctx, db); got != 0 {
		t.Errorf("check_ins row count after unauthorized requests = %d, want 0", got)
	}

	records := decodeLogRecords(t, &logs)
	for _, msg := range []string{"check-in created", "check-in current state failed", "check-in history failed"} {
		if found := messageRecords(records, msg); len(found) != 0 {
			t.Errorf("%s log records = %d, want none; logs = %s", msg, len(found), logs.String())
		}
	}
	for _, token := range []string{unknownToken, expiredToken} {
		assertNoSecretLeaks(t, logs.String(), token, auth.HashToken(token))
	}
}

func TestCheckInsReadIntegrationInvalidPagination(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	var logs bytes.Buffer
	handler := NewHandler(pool, testCheckInCooldown, newTestLogger(slog.LevelInfo, &logs))

	const rawPassword = "  ReadPageP4ss  "
	registerLoginTestUser(t, handler, "read_page_user", rawPassword)
	token := loginIntegrationToken(t, handler, "read_page_user", rawPassword)

	zeroTimeCursor := base64.RawURLEncoding.EncodeToString([]byte("0001-01-01T00:00:00Z|00000000-0000-4000-8000-000000000001"))

	queries := []struct {
		name  string
		query string
	}{
		{name: "zero limit", query: "limit=0"},
		{name: "limit above maximum", query: "limit=101"},
		{name: "non-numeric limit", query: "limit=abc"},
		{name: "empty limit", query: "limit="},
		{name: "invalid cursor", query: "cursor=invalid"},
		{name: "empty cursor", query: "cursor="},
		{name: "zero-time cursor", query: "cursor=" + zeroTimeCursor},
		{name: "unknown parameter", query: "status=wearing_underwear"},
	}

	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			logLenBefore := logs.Len()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, newCheckInReadIntegrationRequest(http.MethodGet, meCheckInsPath+"?"+tc.query, token))

			assertCheckInJSONError(t, response, http.StatusBadRequest, "invalid request")
			if got := dbtest.CountCheckInsRows(t, ctx, db); got != 0 {
				t.Errorf("check_ins row count = %d, want 0", got)
			}
			if logs.Len() != logLenBefore {
				t.Errorf("invalid pagination produced %d additional log bytes, want none; logs = %s", logs.Len()-logLenBefore, logs.String())
			}
		})
	}

	records := decodeLogRecords(t, &logs)
	for _, msg := range []string{"check-in history failed", "check-in created"} {
		if found := messageRecords(records, msg); len(found) != 0 {
			t.Errorf("%s log records = %d, want none; logs = %s", msg, len(found), logs.String())
		}
	}
}

func TestCheckInsReadIntegrationDatabaseFailure(t *testing.T) {
	cfg := dbtest.RequireConfig(t)
	t.Parallel()

	ctx := dbtest.Context(t)
	db, pool := dbtest.NewRepositoryEnv(t, ctx, cfg)

	const rawPassword = "  ReadFailP4ss  "

	setupLogs := discardLogger()
	setupHandler := NewHandler(pool, testCheckInCooldown, setupLogs)
	registerLoginTestUser(t, setupHandler, "read_fail_user", rawPassword)
	token := loginIntegrationToken(t, setupHandler, "read_fail_user", rawPassword)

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

	countBefore := dbtest.CountCheckInsRows(t, ctx, db)

	tests := []struct {
		name       string
		target     string
		logMessage string
		newNext    func(*slog.Logger) http.Handler
	}{
		{
			name:       "current state",
			target:     currentCheckInPath,
			logMessage: "check-in current state failed",
			newNext: func(logger *slog.Logger) http.Handler {
				return newCurrentCheckInHandler(checkin.NewRepository(closedPool), testCheckInCooldown, logger)
			},
		},
		{
			name:       "history",
			target:     meCheckInsPath,
			logMessage: "check-in history failed",
			newNext: func(logger *slog.Logger) http.Handler {
				return newCheckInHistoryHandler(checkin.NewRepository(closedPool), logger)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := newTestLogger(slog.LevelInfo, &logs)

			protected := requireAuth(session.NewRepository(pool), time.Now, logger, tc.newNext(logger))

			response := httptest.NewRecorder()
			protected.ServeHTTP(response, newCheckInReadIntegrationRequest(http.MethodGet, tc.target, token))

			assertCheckInJSONError(t, response, http.StatusInternalServerError, "internal server error")
			assertNoSecretLeaks(t, response.Body.String(),
				"closed pool", cfg.Host, dbName, token, auth.HashToken(token), rawPassword, "wearing_underwear", "user_id")

			if got := dbtest.CountCheckInsRows(t, ctx, db); got != countBefore {
				t.Errorf("check_ins row count = %d, want %d", got, countBefore)
			}

			records := decodeLogRecords(t, &logs)
			if created := messageRecords(records, "check-in created"); len(created) != 0 {
				t.Errorf("check-in created log records = %d, want none; logs = %s", len(created), logs.String())
			}
			failed := messageRecords(records, tc.logMessage)
			if len(failed) != 1 {
				t.Fatalf("%s log records = %d, want 1; logs = %s", tc.logMessage, len(failed), logs.String())
			}
			if failed[0]["level"] != "ERROR" {
				t.Errorf("error log level = %v, want ERROR", failed[0]["level"])
			}
			if errText, ok := failed[0]["error"].(string); !ok || strings.TrimSpace(errText) == "" {
				t.Errorf("error log error = %v, want non-empty string", failed[0]["error"])
			}

			assertNoSecretLeaks(t, logs.String(), token, auth.HashToken(token), rawPassword, "read_fail_user")
		})
	}
}
