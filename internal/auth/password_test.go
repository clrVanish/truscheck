package auth

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

type phcParts struct {
	algorithm string
	version   string
	memory    uint32
	time      uint32
	threads   uint8
	salt      []byte
	key       []byte
}

func parsePHC(t *testing.T, hash string) phcParts {
	t.Helper()

	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" {
		t.Fatalf("hash %q split into %d segments, want 6 with empty leading segment", hash, len(parts))
	}

	params := make(map[string]string, 3)
	for _, pair := range strings.Split(parts[3], ",") {
		key, value, ok := strings.Cut(pair, "=")
		if !ok {
			t.Fatalf("hash %q has malformed param %q", hash, pair)
		}
		params[key] = value
	}

	memory, err := strconv.ParseUint(params["m"], 10, 32)
	if err != nil {
		t.Fatalf("hash %q has invalid m param: %v", hash, err)
	}
	timeCost, err := strconv.ParseUint(params["t"], 10, 32)
	if err != nil {
		t.Fatalf("hash %q has invalid t param: %v", hash, err)
	}
	threads, err := strconv.ParseUint(params["p"], 10, 8)
	if err != nil {
		t.Fatalf("hash %q has invalid p param: %v", hash, err)
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		t.Fatalf("hash %q has invalid salt encoding: %v", hash, err)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		t.Fatalf("hash %q has invalid key encoding: %v", hash, err)
	}

	return phcParts{
		algorithm: parts[1],
		version:   parts[2],
		memory:    uint32(memory),
		time:      uint32(timeCost),
		threads:   uint8(threads),
		salt:      salt,
		key:       key,
	}
}

func TestValidatePassword(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "minimum 8 bytes", input: "12345678"},
		{name: "maximum 128 bytes", input: strings.Repeat("a", 128)},
		{name: "8 bytes with surrounding spaces not trimmed", input: "  abcd  "},
		{name: "surrounding spaces count towards length", input: "  password  "},
		{name: "unicode bytes allowed", input: "пароль123"},
		{name: "empty", input: "", wantErr: true},
		{name: "7 bytes", input: "1234567", wantErr: true},
		{name: "129 bytes", input: strings.Repeat("b", 129), wantErr: true},
		{name: "128 bytes plus trailing space", input: strings.Repeat("b", 128) + " ", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := ValidatePassword(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ValidatePassword(%q) error = nil, want error", tc.input)
				}
				if !errors.Is(err, ErrInvalidPassword) {
					t.Fatalf("ValidatePassword(%q) error = %v, want ErrInvalidPassword", tc.input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidatePassword(%q) error = %v", tc.input, err)
			}
		})
	}
}

func TestValidatePasswordDoesNotEchoPassword(t *testing.T) {
	t.Parallel()

	tooShort := "markS3!" // 8 bytes? no: keep it under the minimum
	if len(tooShort) >= PasswordMinLength {
		t.Fatalf("test fixture length = %d, want less than %d", len(tooShort), PasswordMinLength)
	}
	tooLong := strings.Repeat("x", PasswordMaxLength) + "markerP4ss"

	for _, password := range []string{tooShort, tooLong} {
		err := ValidatePassword(password)
		if err == nil {
			t.Fatalf("ValidatePassword(password of %d bytes) error = nil, want error", len(password))
		}
		if strings.Contains(err.Error(), "markS3") || strings.Contains(err.Error(), "markerP4ss") {
			t.Fatalf("ValidatePassword error %q echoes the password", err.Error())
		}
	}
}

func TestHashPasswordRejectsInvalidPasswords(t *testing.T) {
	t.Parallel()

	tooShort := "markS3!"
	if len(tooShort) >= PasswordMinLength {
		t.Fatalf("test fixture length = %d, want less than %d", len(tooShort), PasswordMinLength)
	}
	tooLong := strings.Repeat("x", PasswordMaxLength) + "markerP4ss"

	tests := []struct {
		name     string
		password string
		marker   string
	}{
		{name: "empty", password: ""},
		{name: "7 bytes", password: tooShort, marker: "markS3"},
		{name: "129 bytes", password: tooLong, marker: "markerP4ss"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			hash, err := HashPassword(tc.password)
			if err == nil {
				t.Fatalf("HashPassword(password of %d bytes) error = nil, want error", len(tc.password))
			}
			if !errors.Is(err, ErrInvalidPassword) {
				t.Fatalf("HashPassword error = %v, want ErrInvalidPassword", err)
			}
			if hash != "" {
				t.Fatalf("HashPassword returned hash %q for invalid password, want empty string", hash)
			}
			if tc.marker != "" && strings.Contains(err.Error(), tc.marker) {
				t.Fatalf("HashPassword error %q echoes the password", err.Error())
			}
		})
	}
}

func TestHashPasswordFormat(t *testing.T) {
	t.Parallel()

	const password = "markerP4ssw0rd!"

	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	const wantPrefix = "$argon2id$v=19$m=65536,t=3,p=2$"
	if !strings.HasPrefix(hash, wantPrefix) {
		t.Fatalf("HashPassword() = %q, want prefix %q", hash, wantPrefix)
	}

	parsed := parsePHC(t, hash)
	if parsed.algorithm != "argon2id" {
		t.Fatalf("hash algorithm = %q, want argon2id", parsed.algorithm)
	}
	if parsed.version != "v=19" {
		t.Fatalf("hash version = %q, want v=19", parsed.version)
	}
	if parsed.memory != 65536 || parsed.time != 3 || parsed.threads != 2 {
		t.Fatalf("hash params = m=%d,t=%d,p=%d, want m=65536,t=3,p=2", parsed.memory, parsed.time, parsed.threads)
	}
	if len(parsed.salt) != 16 {
		t.Fatalf("salt length = %d, want 16", len(parsed.salt))
	}
	if len(parsed.key) != 32 {
		t.Fatalf("key length = %d, want 32", len(parsed.key))
	}
	if strings.Contains(hash, password) {
		t.Fatalf("hash %q contains the plaintext password", hash)
	}
	segments := strings.Split(hash, "$")
	if strings.Contains(segments[4], "=") || strings.Contains(segments[5], "=") {
		t.Fatalf("hash %q contains base64 padding in salt/key, want unpadded raw base64", hash)
	}
}

func TestHashPasswordUsesUniqueSalt(t *testing.T) {
	t.Parallel()

	const password = "correct horse battery"

	first, err := HashPassword(password)
	if err != nil {
		t.Fatalf("first HashPassword() error = %v", err)
	}
	second, err := HashPassword(password)
	if err != nil {
		t.Fatalf("second HashPassword() error = %v", err)
	}

	firstParsed := parsePHC(t, first)
	secondParsed := parsePHC(t, second)

	if bytes.Equal(firstParsed.salt, secondParsed.salt) {
		t.Fatalf("two hashes share salt %v, want unique salt per call", firstParsed.salt)
	}
	if bytes.Equal(firstParsed.key, secondParsed.key) {
		t.Fatalf("two hashes share key %v, want unique key per call", firstParsed.key)
	}
	if first == second {
		t.Fatalf("HashPassword() returned identical hashes %q for the same password", first)
	}
}

func TestHashPasswordDoesNotTrimPassword(t *testing.T) {
	t.Parallel()

	const (
		rawPassword     = "  password  "
		trimmedPassword = "password"
	)

	hash, err := HashPassword(rawPassword)
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	parsed := parsePHC(t, hash)

	rawKey := argon2.IDKey([]byte(rawPassword), parsed.salt, parsed.time, parsed.memory, parsed.threads, uint32(len(parsed.key)))
	trimmedKey := argon2.IDKey([]byte(trimmedPassword), parsed.salt, parsed.time, parsed.memory, parsed.threads, uint32(len(parsed.key)))

	if !bytes.Equal(parsed.key, rawKey) {
		t.Fatalf("stored key does not match Argon2id of the raw password; HashPassword likely altered the input")
	}
	if bytes.Equal(parsed.key, trimmedKey) {
		t.Fatalf("stored key matches Argon2id of the trimmed password; HashPassword silently trims input")
	}
}

type argon2SlotHolds struct {
	releases []func()
}

func holdAllArgon2Slots(t *testing.T) *argon2SlotHolds {
	t.Helper()

	held := &argon2SlotHolds{}
	for i := 0; i < maxConcurrentArgon2; i++ {
		held.releases = append(held.releases, acquireArgon2Slot())
	}

	t.Cleanup(held.releaseAll)

	return held
}

func (h *argon2SlotHolds) releaseOne() {
	release := h.releases[0]
	h.releases = h.releases[1:]
	release()
}

func (h *argon2SlotHolds) releaseAll() {
	for _, release := range h.releases {
		release()
	}
	h.releases = nil
}

func TestArgon2ConcurrencyLimit(t *testing.T) {
	const password = "concurrency limit password"

	held := holdAllArgon2Slots(t)

	type hashResult struct {
		hash string
		err  error
	}
	results := make(chan hashResult, 1)

	go func() {
		hash, err := HashPassword(password)
		results <- hashResult{hash: hash, err: err}
	}()

	select {
	case result := <-results:
		t.Fatalf("HashPassword finished while all %d slots were held (result = %+v)", maxConcurrentArgon2, result)
	case <-time.After(200 * time.Millisecond):
	}

	held.releaseOne()

	var result hashResult
	select {
	case result = <-results:
	case <-time.After(5 * time.Second):
		t.Fatal("HashPassword did not finish within 5s after a slot was released")
	}

	if result.err != nil {
		t.Fatalf("HashPassword() error = %v", result.err)
	}
	if !strings.HasPrefix(result.hash, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("HashPassword() = %q, want argon2id PHC hash", result.hash)
	}

	held.releaseAll()

	if got := len(argon2Slots); got != 0 {
		t.Fatalf("argon2Slots length after release = %d, want 0", got)
	}
}

func TestVerifyPasswordMalformedHashDoesNotWaitForSlot(t *testing.T) {
	held := holdAllArgon2Slots(t)

	matched, err := VerifyPassword("password-value", "plain-text")
	if matched {
		t.Fatal("VerifyPassword(malformed hash) = true, want false")
	}
	if !errors.Is(err, ErrMalformedHash) {
		t.Fatalf("VerifyPassword(malformed hash) error = %v, want ErrMalformedHash", err)
	}

	held.releaseAll()
}

func TestVerifyPasswordBlocksUntilSlotAvailable(t *testing.T) {
	const password = "slot wait password"

	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}

	held := holdAllArgon2Slots(t)

	type verifyResult struct {
		matched bool
		err     error
	}
	results := make(chan verifyResult, 1)

	go func() {
		matched, err := VerifyPassword(password, hash)
		results <- verifyResult{matched: matched, err: err}
	}()

	select {
	case result := <-results:
		t.Fatalf("VerifyPassword finished while all %d slots were held (result = %+v)", maxConcurrentArgon2, result)
	case <-time.After(200 * time.Millisecond):
	}

	held.releaseOne()

	var result verifyResult
	select {
	case result = <-results:
	case <-time.After(5 * time.Second):
		t.Fatal("VerifyPassword did not finish within 5s after a slot was released")
	}

	if result.err != nil {
		t.Fatalf("VerifyPassword() error = %v", result.err)
	}
	if !result.matched {
		t.Fatal("VerifyPassword(correct password) = false, want true")
	}

	held.releaseAll()

	if got := len(argon2Slots); got != 0 {
		t.Fatalf("argon2Slots length after release = %d, want 0", got)
	}
}
