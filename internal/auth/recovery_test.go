package auth

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestGenerateRecoveryCodeFormat(t *testing.T) {
	t.Parallel()

	code, err := GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("GenerateRecoveryCode() error = %v", err)
	}
	if len(code) != 32 {
		t.Fatalf("GenerateRecoveryCode() length = %d, want 32", len(code))
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		isUpper := c >= 'A' && c <= 'Z'
		isDigit := c >= '2' && c <= '7'
		if !isUpper && !isDigit {
			t.Fatalf("GenerateRecoveryCode() = %q contains invalid character %q", code, c)
		}
	}
	if strings.Contains(code, "=") {
		t.Fatalf("GenerateRecoveryCode() = %q contains padding", code)
	}
}

func TestGenerateRecoveryCodeUnique(t *testing.T) {
	t.Parallel()

	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		code, err := GenerateRecoveryCode()
		if err != nil {
			t.Fatalf("GenerateRecoveryCode() call %d error = %v", i, err)
		}
		if _, ok := seen[code]; ok {
			t.Fatalf("GenerateRecoveryCode() repeated code %q", code)
		}
		seen[code] = struct{}{}
	}
}

func TestHashRecoveryCodeFormat(t *testing.T) {
	t.Parallel()

	code, err := GenerateRecoveryCode()
	if err != nil {
		t.Fatalf("GenerateRecoveryCode() error = %v", err)
	}

	hash, err := HashRecoveryCode(code)
	if err != nil {
		t.Fatalf("HashRecoveryCode() error = %v", err)
	}

	const wantPrefix = "$argon2id$v=19$m=65536,t=3,p=2$"
	if !strings.HasPrefix(hash, wantPrefix) {
		t.Fatalf("HashRecoveryCode() = %q, want prefix %q", hash, wantPrefix)
	}
	if strings.Contains(hash, code) {
		t.Fatalf("HashRecoveryCode() = %q contains the plaintext code", hash)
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
	segments := strings.Split(hash, "$")
	if strings.Contains(segments[4], "=") || strings.Contains(segments[5], "=") {
		t.Fatalf("hash %q contains base64 padding in salt/key, want unpadded raw base64", hash)
	}
}

func TestHashRecoveryCodeUsesUniqueSalt(t *testing.T) {
	t.Parallel()

	const code = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"

	first, err := HashRecoveryCode(code)
	if err != nil {
		t.Fatalf("first HashRecoveryCode() error = %v", err)
	}
	second, err := HashRecoveryCode(code)
	if err != nil {
		t.Fatalf("second HashRecoveryCode() error = %v", err)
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
		t.Fatalf("HashRecoveryCode() returned identical hashes %q for the same code", first)
	}
}

func TestHashRecoveryCodeNoPasswordPolicy(t *testing.T) {
	t.Parallel()

	for _, code := range []string{"abc", strings.Repeat("A", 129)} {
		hash, err := HashRecoveryCode(code)
		if err != nil {
			t.Fatalf("HashRecoveryCode(code of %d bytes) error = %v", len(code), err)
		}
		const wantPrefix = "$argon2id$v=19$m=65536,t=3,p=2$"
		if !strings.HasPrefix(hash, wantPrefix) {
			t.Fatalf("HashRecoveryCode(code of %d bytes) = %q, want prefix %q", len(code), hash, wantPrefix)
		}
	}
}

func TestHashRecoveryCodeRejectsEmpty(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		code string
	}{
		{name: "empty", code: ""},
		{name: "whitespace only", code: " \t\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			hash, err := HashRecoveryCode(tc.code)
			if err == nil {
				t.Fatalf("HashRecoveryCode(%q) error = nil, want error", tc.code)
			}
			if !errors.Is(err, ErrInvalidRecoveryCode) {
				t.Fatalf("HashRecoveryCode(%q) error = %v, want ErrInvalidRecoveryCode", tc.code, err)
			}
			if hash != "" {
				t.Fatalf("HashRecoveryCode(%q) returned hash %q, want empty string", tc.code, hash)
			}
		})
	}
}

func TestHashRecoveryCodeDoesNotEchoCode(t *testing.T) {
	t.Parallel()

	const marker = "markCODE7"
	hash, err := HashRecoveryCode("\t \n" + marker)
	if err != nil {
		t.Fatalf("HashRecoveryCode(marker) error = %v", err)
	}
	if strings.Contains(hash, marker) {
		t.Fatalf("hash %q contains the plaintext code marker", hash)
	}
}
