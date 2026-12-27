package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"truscheck/internal/config"
)

func TestHealthHandler(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantBody   string
	}{
		{
			name:       "health endpoint",
			method:     http.MethodGet,
			path:       healthPath,
			wantStatus: http.StatusOK,
			wantBody:   "ok",
		},
		{
			name:       "unknown endpoint",
			method:     http.MethodGet,
			path:       "/unknown",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "unsupported method",
			method:     http.MethodPost,
			path:       healthPath,
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "unsupported method and unknown endpoint",
			method:     http.MethodPost,
			path:       "/unknown",
			wantStatus: http.StatusNotFound,
		},
	}

	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(tc.method, tc.path, nil)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != tc.wantStatus {
				t.Errorf("handler status = %d, want %d", response.Code, tc.wantStatus)
			}

			if tc.wantBody != "" && response.Body.String() != tc.wantBody {
				t.Errorf("handler body = %q, want %q", response.Body.String(), tc.wantBody)
			}

			if tc.wantStatus == http.StatusOK {
				gotContentType := response.Header().Get("Content-Type")

				if gotContentType != "text/plain; charset=utf-8" {
					t.Errorf("Content-Type = %q, want text/plain; charset=utf-8", gotContentType)
				}
			}
		})
	}
}

func TestHealthHandlerMethodNotAllowedHeader(t *testing.T) {
	handler := NewHandler(nil, config.DefaultCheckInCooldown, discardLogger())

	request := httptest.NewRequest(http.MethodPost, healthPath, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("handler status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}

	allow := response.Header().Get("Allow")

	if !strings.Contains(allow, http.MethodGet) {
		t.Errorf("Allow header = %q, want GET", allow)
	}
}
