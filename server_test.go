package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthServer(t *testing.T) {

	tests := []struct {
		name       string
		method     string
		path       string
		wantBody   string
		wantStatus int
	}{
		{name: "return 200", method: http.MethodGet, path: "/health", wantBody: "Ok", wantStatus: http.StatusOK},
		{name: "return 404", method: http.MethodGet, path: "/unknown", wantBody: "", wantStatus: http.StatusNotFound},
		{name: "return 405", method: http.MethodPost, path: "/health", wantBody: "", wantStatus: http.StatusMethodNotAllowed},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequest(tc.method, tc.path, nil)

			if err != nil {
				t.Fatalf("%v", err)
			}

			response := httptest.NewRecorder()

			HealthServer(response, request)

			gotStatus := response.Result().StatusCode
			gotBody := response.Body.String()

			if gotStatus != tc.wantStatus || gotBody != tc.wantBody {
				t.Errorf("got %d %s, want %d %s", gotStatus, gotBody, tc.wantStatus, tc.wantBody)
			}
		})
	}
}
