package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGETHealth(t *testing.T) {

	runner(t, "return 200", http.MethodGet, "/health", "Ok", 200)

	runner(t, "return 404", http.MethodGet, "/unknown", "", 404)

	runner(t, "return 405", http.MethodPost, "/health", "", 405)
}

func runner(t *testing.T, description, method, path, wantBody string, wantStatus int) {
	t.Helper()

	t.Run(description, func(t *testing.T) {
		request, err := http.NewRequest(method, path, nil)

		if err != nil {
			t.Fatalf("%v", err)
		}

		response := httptest.NewRecorder()

		HealthServer(response, request)

		gotStatus := response.Result().StatusCode
		gotBody := response.Body.String()

		if gotStatus != wantStatus || gotBody != wantBody {
			t.Errorf("got %d %s, want %d %s", gotStatus, gotBody, wantStatus, wantBody)
		}

	})
}