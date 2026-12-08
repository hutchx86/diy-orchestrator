// Package websession signs the orchestrator's own session cookie. It carries
// identity only, never a token or secret from the identity provider.
package websession

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Session is the signed cookie payload.
type Session struct {
	// ID identifies one session so a logout can revoke it.
	ID string `json:"sid,omitempty"`
	// Generation must match the issuer's current generation; bumping it
	// ends every session at once.
	Generation uint64    `json:"gen,omitempty"`
	UserEpoch  uint64    `json:"uepoch,omitempty"`
	Subject    string    `json:"sub"`
	Email      string    `json:"email"`
	Expiry     time.Time `json:"exp"`
}

// ErrInvalidSession covers a missing, malformed, tampered or expired cookie.
var ErrInvalidSession = errors.New("websession: invalid or expired session")

// Sign encodes and HMAC-signs s.
func Sign(key []byte, s Session) (string, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return "", fmt.Errorf("websession: encode: %w", err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(data) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Parse verifies the signature and expiry.
func Parse(key []byte, cookieValue string) (Session, error) {
	dataPart, sigPart, ok := strings.Cut(cookieValue, ".")
	if !ok {
		return Session{}, ErrInvalidSession
	}
	data, err := base64.RawURLEncoding.DecodeString(dataPart)
	if err != nil {
		return Session{}, ErrInvalidSession
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return Session{}, ErrInvalidSession
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return Session{}, ErrInvalidSession
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return Session{}, ErrInvalidSession
	}
	if time.Now().After(s.Expiry) {
		return Session{}, ErrInvalidSession
	}
	return s, nil
}
