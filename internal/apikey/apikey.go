// Package apikey issues and verifies high-entropy bearer keys. Only an HMAC
// digest is stored. The plaintext is shown once, at creation.
package apikey

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Prefix marks a key as an orchestrator API key.
const Prefix = "diyo"

// ScopeReport allows posting monitoring reports.
const ScopeReport = "report:write"

// ScopeControl allows fetching and completing control commands.
const ScopeControl = "control:execute"

// ValidScope reports whether scope is one the orchestrator understands.
func ValidScope(scope string) bool {
	switch scope {
	case ScopeReport, ScopeControl:
		return true
	}
	return false
}

// PepperEnv overrides the on-disk HMAC pepper.
const PepperEnv = "DIY_ORCHESTRATOR_PEPPER"

// Key is the persisted record. Hash is an HMAC-SHA256 digest, never the key.
type Key struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"project_id"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes"`
	Hash       string     `json:"hash"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// PublicKey is what an admin API returns. It never carries the hash.
type PublicKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// ErrRevoked and ErrExpired are returned by Usable.
var (
	ErrRevoked = errors.New("apikey: key revoked")
	ErrExpired = errors.New("apikey: key expired")
)

// Generate creates a 256-bit key and returns its one-time plaintext.
func Generate(pepper []byte, projectID, name string, scopes []string, ttl time.Duration, now time.Time) (string, Key, error) {
	if len(pepper) < 16 {
		return "", Key{}, errors.New("apikey: pepper must be at least 16 bytes")
	}
	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return "", Key{}, fmt.Errorf("apikey: generate id: %w", err)
	}
	secretBytes := make([]byte, 32)
	if _, err := rand.Read(secretBytes); err != nil {
		return "", Key{}, fmt.Errorf("apikey: generate secret: %w", err)
	}
	id := hex.EncodeToString(idBytes)
	secret := hex.EncodeToString(secretBytes)
	token := Prefix + "_" + id + "_" + secret

	k := Key{
		ID:        id,
		ProjectID: projectID,
		Name:      name,
		Scopes:    append([]string(nil), scopes...),
		Hash:      digest(pepper, secret),
		CreatedAt: now.UTC(),
	}
	if ttl > 0 {
		exp := k.CreatedAt.Add(ttl)
		k.ExpiresAt = &exp
	}
	return token, k, nil
}

// Parse splits and syntactically validates a token.
func Parse(token string) (id, secret string, ok bool) {
	rest, found := strings.CutPrefix(token, Prefix+"_")
	if !found {
		return "", "", false
	}
	id, secret, found = strings.Cut(rest, "_")
	if !found || strings.Contains(secret, "_") {
		return "", "", false
	}
	if len(id) != 16 || len(secret) != 64 {
		return "", "", false
	}
	if !isHex(id) || !isHex(secret) {
		return "", "", false
	}
	return id, secret, true
}

// Verify checks a token against a stored key in constant time.
func (k Key) Verify(pepper []byte, token string) bool {
	id, secret, ok := Parse(token)
	if !ok || id != k.ID {
		return false
	}
	expected := digest(pepper, secret)
	return hmac.Equal([]byte(expected), []byte(k.Hash))
}

// Usable reports whether the key is active at now.
func (k Key) Usable(now time.Time) error {
	if k.RevokedAt != nil {
		return ErrRevoked
	}
	if k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) {
		return ErrExpired
	}
	return nil
}

// HasScope reports whether the key carries scope.
func (k Key) HasScope(scope string) bool {
	for _, s := range k.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// Public returns the safe representation.
func (k Key) Public() PublicKey {
	return PublicKey{
		ID:         k.ID,
		Name:       k.Name,
		Scopes:     append([]string(nil), k.Scopes...),
		CreatedAt:  k.CreatedAt,
		ExpiresAt:  k.ExpiresAt,
		LastUsedAt: k.LastUsedAt,
		RevokedAt:  k.RevokedAt,
	}
}

func digest(pepper []byte, secretHex string) string {
	mac := hmac.New(sha256.New, pepper)
	mac.Write([]byte(secretHex))
	return hex.EncodeToString(mac.Sum(nil))
}

func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// LoadOrCreatePepper reads the HMAC pepper from the environment or path, and
// creates a 32-byte pepper with O_EXCL on first use. Losing it invalidates
// every issued key.
func LoadOrCreatePepper(path string) ([]byte, error) {
	if v := strings.TrimSpace(os.Getenv(PepperEnv)); v != "" {
		return decodePepper(v)
	}
	if raw, err := os.ReadFile(path); err == nil {
		return decodePepper(strings.TrimSpace(string(raw)))
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("apikey: read pepper: %w", err)
	}

	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("apikey: generate pepper: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("apikey: create state dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil, fmt.Errorf("apikey: read raced pepper: %w", readErr)
		}
		return decodePepper(strings.TrimSpace(string(raw)))
	}
	if err != nil {
		return nil, fmt.Errorf("apikey: create pepper: %w", err)
	}
	if _, err := f.WriteString(hex.EncodeToString(b) + "\n"); err != nil {
		f.Close()
		return nil, fmt.Errorf("apikey: write pepper: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return nil, fmt.Errorf("apikey: sync pepper: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("apikey: close pepper: %w", err)
	}
	return b, nil
}

// DecodePepper validates a pepper supplied outside the environment, so a
// caller can keep it out of child-process environments.
func DecodePepper(value string) ([]byte, error) {
	return decodePepper(strings.TrimSpace(value))
}

func decodePepper(s string) ([]byte, error) {
	if b, err := hex.DecodeString(s); err == nil && len(b) >= 32 {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil && len(b) >= 32 {
		return b, nil
	}
	return nil, fmt.Errorf("apikey: pepper must be at least 32 bytes, hex or base64 encoded")
}
