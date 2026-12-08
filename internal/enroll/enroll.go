// Package enroll issues short-lived, single-use tokens that a freshly
// provisioned host exchanges for its project keys.
package enroll

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Prefix marks an enrollment token so it cannot be mistaken for an API key.
const Prefix = "diyoe_"

// DefaultTTL is how long an issued command stays usable.
const DefaultTTL = 30 * time.Minute

// ErrClosed is returned when the manager has no room for another token.
var ErrClosed = errors.New("enroll: too many pending tokens")

// Record is what a redeemed token yields. It holds plaintext keys in memory
// only; the map is keyed by the token digest.
type Record struct {
	ProjectID      string
	ProjectName    string
	Kind           string
	ReportKey      string
	ControlKey     string
	ReportInterval int
	CreatedAt      time.Time
}

type entry struct {
	rec     Record
	expires time.Time
}

// Manager owns pending enrollment tokens. A restart drops them, which only
// invalidates commands that were never run.
type Manager struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]entry
}

// New builds a manager. A non-positive ttl uses DefaultTTL.
func New(ttl time.Duration, now func() time.Time) *Manager {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if now == nil {
		now = time.Now
	}
	return &Manager{ttl: ttl, now: now, entries: make(map[string]entry)}
}

// Issue mints a token for the record and returns it once. Only the digest is
// kept.
func (m *Manager) Issue(rec Record) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("enroll: token: %w", err)
	}
	token := Prefix + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))

	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.prune(now)
	if len(m.entries) >= 1024 {
		return "", ErrClosed
	}
	rec.CreatedAt = now
	m.entries[hex.EncodeToString(sum[:])] = entry{rec: rec, expires: now.Add(m.ttl)}
	return token, nil
}

// Peek returns a token's record without consuming it.
func (m *Manager) Peek(token string) (Record, bool) {
	sum := sha256.Sum256([]byte(token))
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.entries[hex.EncodeToString(sum[:])]
	if !ok || !m.now().Before(item.expires) {
		return Record{}, false
	}
	return item.rec, true
}

// Redeem consumes a token and returns its record. A second call fails, as does
// a call after the TTL.
func (m *Manager) Redeem(token string) (Record, bool) {
	sum := sha256.Sum256([]byte(token))
	key := hex.EncodeToString(sum[:])

	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	item, ok := m.entries[key]
	if !ok {
		return Record{}, false
	}
	delete(m.entries, key)
	if !now.Before(item.expires) {
		return Record{}, false
	}
	return item.rec, true
}

// Revoke discards a pending token. It is used when the deployment that the
// token was issued for could not be queued.
func (m *Manager) Revoke(token string) {
	sum := sha256.Sum256([]byte(token))
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, hex.EncodeToString(sum[:]))
}

// ExpiresAt reports when a token was minted and when it dies, for the UI.
func (m *Manager) ExpiresAt(issued time.Time) time.Time {
	return issued.Add(m.ttl)
}

func (m *Manager) prune(now time.Time) {
	for k, v := range m.entries {
		if !now.Before(v.expires) {
			delete(m.entries, k)
		}
	}
}
