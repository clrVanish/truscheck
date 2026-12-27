package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"
)

const (
	maxJSONBodyBytes = 16 << 10
	requestDBTimeout = 5 * time.Second
)

const (
	msgInvalidRequest       = "invalid request"
	msgUnsupportedMediaType = "unsupported media type"
	msgRequestBodyTooLarge  = "request body too large"
	msgInternalServerError  = "internal server error"
)

var errTrailingJSON = errors.New("unexpected trailing JSON content")

type errorResponse struct {
	Error string `json:"error"`
}

func isJSONContentType(header string) bool {
	mediaType, _, err := mime.ParseMediaType(header)
	if err != nil {
		return false
	}

	return mediaType == "application/json"
}

func decodeJSONRequest(r *http.Request, dst any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		return err
	}

	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errTrailingJSON
		}

		return err
	}

	return nil
}

func writeDecodeError(w http.ResponseWriter, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		writeError(w, http.StatusRequestEntityTooLarge, msgRequestBodyTooLarge)
		return
	}

	writeError(w, http.StatusBadRequest, msgInvalidRequest)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}

// ceilSeconds rounds a duration up to whole seconds.
func ceilSeconds(d time.Duration) int64 {
	seconds := int64(d / time.Second)
	if d%time.Second > 0 {
		seconds++
	}

	return seconds
}

// setRetryAfterHeader sets Retry-After to d rounded up to whole seconds, at
// least 1.
func setRetryAfterHeader(w http.ResponseWriter, d time.Duration) {
	seconds := ceilSeconds(d)
	if seconds < 1 {
		seconds = 1
	}

	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	_ = json.NewEncoder(w).Encode(payload)
}
