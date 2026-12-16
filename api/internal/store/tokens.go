package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

// TokenCipher encrypts the Cognito tokens a Session row carries with
// AES-256-GCM, on top of DynamoDB's own encryption at rest, so a leaked
// export, backup, or read-only credential doesn't hand out live refresh
// tokens (SECURITY.md §5.6). Each value is bound to its session id and
// attribute, so it can't be pasted into another row.
type TokenCipher struct {
	aead cipher.AEAD
}

// ErrNoTokenCipher means the process was started without a session token
// key; only cmd/api needs one.
var ErrNoTokenCipher = errors.New("store: no session token key configured")

// ErrSessionUnreadable is returned for a Session whose tokens don't decrypt
// with the current key, e.g. after the key was rotated. It wraps ErrNotFound
// so callers treat it as signed out.
var ErrSessionUnreadable = fmt.Errorf("%w: session tokens unreadable", ErrNotFound)

const sealedTokenPrefix = "v1."

// NewTokenCipher takes a 32-byte key.
func NewTokenCipher(key []byte) (*TokenCipher, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("store: session token key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("store: session token key: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("store: session token key: %w", err)
	}
	return &TokenCipher{aead: aead}, nil
}

// ParseTokenKey decodes a base64 key as stored in SSM
// (`openssl rand -base64 32`).
func ParseTokenKey(s string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("store: session token key is not base64: %w", err)
	}
	return key, nil
}

// LoadTokenCipher builds cmd/api's Session token cipher from
// SESSION_TOKEN_KEY (local dev, e2e) or else the SSM SecureString
// /numun/${ENV}/session/token_key. With DEV_MODE=true and no key it returns
// a random one (ephemeral=true): sessions then end when the API restarts.
func LoadTokenCipher(ctx context.Context) (tc *TokenCipher, ephemeral bool, err error) {
	raw := os.Getenv("SESSION_TOKEN_KEY")
	if raw == "" && os.Getenv("DEV_MODE") == "true" {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, false, err
		}
		tc, err := NewTokenCipher(key)
		return tc, true, err
	}
	if raw == "" {
		env := os.Getenv("ENV")
		if env == "" {
			env = os.Getenv("ENV_NAME")
		}
		if env == "" {
			return nil, false, errors.New("store: SESSION_TOKEN_KEY or ENV is required to load the session token key")
		}
		cfg, err := config.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, false, fmt.Errorf("store: aws config: %w", err)
		}
		name := "/numun/" + env + "/session/token_key"
		out, err := ssm.NewFromConfig(cfg).GetParameter(ctx, &ssm.GetParameterInput{
			Name:           aws.String(name),
			WithDecryption: aws.Bool(true),
		})
		if err != nil {
			return nil, false, fmt.Errorf("store: read %s: %w", name, err)
		}
		if out.Parameter == nil {
			return nil, false, fmt.Errorf("store: read %s: empty parameter", name)
		}
		raw = aws.ToString(out.Parameter.Value)
	}
	key, err := ParseTokenKey(raw)
	if err != nil {
		return nil, false, err
	}
	tc, err = NewTokenCipher(key)
	return tc, false, err
}

func tokenAAD(sessionID, attr string) []byte {
	return []byte("numun-session/" + sessionID + "/" + attr)
}

func (t *TokenCipher) seal(sessionID, attr, plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, t.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("store: token nonce: %w", err)
	}
	sealed := t.aead.Seal(nonce, nonce, []byte(plaintext), tokenAAD(sessionID, attr))
	return sealedTokenPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (t *TokenCipher) open(sessionID, attr, stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	enc, ok := strings.CutPrefix(stored, sealedTokenPrefix)
	if !ok {
		return "", errors.New("token is not sealed")
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return "", fmt.Errorf("token encoding: %w", err)
	}
	n := t.aead.NonceSize()
	if len(raw) < n {
		return "", errors.New("token too short")
	}
	plain, err := t.aead.Open(nil, raw[:n], raw[n:], tokenAAD(sessionID, attr))
	if err != nil {
		return "", fmt.Errorf("token decrypt: %w", err)
	}
	return string(plain), nil
}

func (c *Client) sealToken(sessionID, attr, plaintext string) (string, error) {
	if c.Tokens == nil {
		return "", ErrNoTokenCipher
	}
	return c.Tokens.seal(sessionID, attr, plaintext)
}
