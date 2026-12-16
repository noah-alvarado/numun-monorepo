package store

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func testCipher(t *testing.T, fill byte) *TokenCipher {
	t.Helper()
	tc, err := NewTokenCipher(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		t.Fatalf("NewTokenCipher: %v", err)
	}
	return tc
}

func TestTokenCipherRoundTrip(t *testing.T) {
	tc := testCipher(t, 1)
	sealed, err := tc.seal("s1", "refreshToken", "rt-value")
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if !strings.HasPrefix(sealed, sealedTokenPrefix) || strings.Contains(sealed, "rt-value") {
		t.Fatalf("sealed = %q, want an opaque v1 value", sealed)
	}
	again, _ := tc.seal("s1", "refreshToken", "rt-value")
	if again == sealed {
		t.Fatal("sealing twice gave the same output; nonces must be random")
	}
	got, err := tc.open("s1", "refreshToken", sealed)
	if err != nil || got != "rt-value" {
		t.Fatalf("open = %q, %v; want rt-value", got, err)
	}
}

func TestTokenCipherRejectsMisuse(t *testing.T) {
	tc := testCipher(t, 1)
	sealed, err := tc.seal("s1", "refreshToken", "rt-value")
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	cases := map[string]func() (string, error){
		"other session":   func() (string, error) { return tc.open("s2", "refreshToken", sealed) },
		"other attribute": func() (string, error) { return tc.open("s1", "cachedAccessToken", sealed) },
		"other key":       func() (string, error) { return testCipher(t, 2).open("s1", "refreshToken", sealed) },
		"plaintext row":   func() (string, error) { return tc.open("s1", "refreshToken", "rt-value") },
		"truncated":       func() (string, error) { return tc.open("s1", "refreshToken", sealedTokenPrefix+"AAAA") },
	}
	for name, open := range cases {
		if got, err := open(); err == nil {
			t.Errorf("%s: opened to %q, want an error", name, got)
		}
	}
}

func TestTokenCipherLeavesEmptyValuesEmpty(t *testing.T) {
	tc := testCipher(t, 1)
	if sealed, err := tc.seal("s1", "cachedAccessToken", ""); err != nil || sealed != "" {
		t.Fatalf("seal empty = %q, %v", sealed, err)
	}
	if got, err := tc.open("s1", "cachedAccessToken", ""); err != nil || got != "" {
		t.Fatalf("open empty = %q, %v", got, err)
	}
}

func TestTokenKeyValidation(t *testing.T) {
	if _, err := NewTokenCipher(make([]byte, 16)); err == nil {
		t.Error("16-byte key accepted; want 32 bytes only")
	}
	key, err := ParseTokenKey(" " + base64.StdEncoding.EncodeToString(make([]byte, 32)) + "\n")
	if err != nil || len(key) != 32 {
		t.Fatalf("ParseTokenKey = %d bytes, %v", len(key), err)
	}
	if _, err := ParseTokenKey("not base64!"); err == nil {
		t.Error("ParseTokenKey accepted junk")
	}
}

func TestSessionMethodsNeedACipher(t *testing.T) {
	c := &Client{}
	if _, err := c.sealToken("s1", "refreshToken", "rt"); err != ErrNoTokenCipher {
		t.Fatalf("sealToken without cipher = %v, want ErrNoTokenCipher", err)
	}
	if _, err := sessionFromItem(sessionItem{ID: "s1"}, nil); err != ErrNoTokenCipher {
		t.Fatalf("sessionFromItem without cipher = %v, want ErrNoTokenCipher", err)
	}
}
