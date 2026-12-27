package auth

import (
	"strings"
	"testing"
)

func TestGenerateTokenFormat(t *testing.T) {
	t.Parallel()

	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		token, err := GenerateToken()
		if err != nil {
			t.Fatalf("GenerateToken() call %d error = %v", i, err)
		}
		if len(token) != 43 {
			t.Fatalf("GenerateToken() length = %d, want 43", len(token))
		}
		if strings.Contains(token, "=") {
			t.Fatalf("GenerateToken() = %q contains padding", token)
		}
		for j := 0; j < len(token); j++ {
			c := token[j]
			isUpper := c >= 'A' && c <= 'Z'
			isLower := c >= 'a' && c <= 'z'
			isDigit := c >= '0' && c <= '9'
			isSymbol := c == '_' || c == '-'
			if !isUpper && !isLower && !isDigit && !isSymbol {
				t.Fatalf("GenerateToken() = %q contains invalid character %q", token, c)
			}
		}
		if _, ok := seen[token]; ok {
			t.Fatalf("GenerateToken() repeated token %q", token)
		}
		seen[token] = struct{}{}
	}
}

func TestHashToken(t *testing.T) {
	t.Parallel()

	const (
		token       = "abc"
		wantHash    = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
		otherToken  = "abcd"
		markerToken = "JBSWY3DPEHPK3PXP"
	)

	hash := HashToken(token)
	if hash != wantHash {
		t.Fatalf("HashToken(%q) = %q, want %q", token, hash, wantHash)
	}
	if got := HashToken(token); got != hash {
		t.Fatalf("HashToken(%q) second call = %q, want %q", token, got, hash)
	}
	if hash == token {
		t.Fatalf("HashToken(%q) returned the token itself", token)
	}
	if len(hash) != 64 {
		t.Fatalf("HashToken(%q) length = %d, want 64", token, len(hash))
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			t.Fatalf("HashToken(%q) = %q contains non-lowercase-hex character %q", token, hash, c)
		}
	}
	if HashToken(otherToken) == hash {
		t.Fatalf("HashToken(%q) equals HashToken(%q)", otherToken, token)
	}
	markerHash := HashToken(markerToken)
	if strings.Contains(markerHash, markerToken) {
		t.Fatalf("HashToken(%q) = %q contains the plaintext token", markerToken, markerHash)
	}
}
