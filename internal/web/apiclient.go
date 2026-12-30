package web

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"time"
)

const (
	apiCallTimeout = 5 * time.Second

	apiMePath     = "/api/v1/me"
	apiLoginPath  = "/api/v1/auth/login"
	apiLogoutPath = "/api/v1/auth/logout"
)

type webAPIRequest struct {
	method      string
	path        string
	body        []byte
	bearerToken string
	remoteAddr  string
}

type webAPIResponse struct {
	status int
	header http.Header
	body   []byte
}

type apiCaller struct {
	handler http.Handler
	timeout time.Duration
}

func (c apiCaller) do(ctx context.Context, req webAPIRequest) (webAPIResponse, error) {
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	var body io.Reader = http.NoBody
	if req.body != nil {
		body = bytes.NewReader(req.body)
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.method, req.path, body)
	if err != nil {
		return webAPIResponse{}, fmt.Errorf("web: build api request: %w", err)
	}
	httpReq.RemoteAddr = req.remoteAddr

	if req.body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if req.bearerToken != "" {
		httpReq.Header.Set("Authorization", "Bearer "+req.bearerToken)
	}

	recorder := httptest.NewRecorder()
	c.handler.ServeHTTP(recorder, httpReq)

	if err := ctx.Err(); err != nil {
		return webAPIResponse{}, fmt.Errorf("web: api call: %w", err)
	}

	header := make(http.Header, len(recorder.Header()))
	for name, values := range recorder.Header() {
		header[name] = append([]string(nil), values...)
	}

	return webAPIResponse{
		status: recorder.Code,
		header: header,
		body:   append([]byte(nil), recorder.Body.Bytes()...),
	}, nil
}
