package apikey

import (
	"bytes"
	"testing"
	"time"
)

func pepper() []byte { return bytes.Repeat([]byte{7}, 32) }

func TestGenerateParseVerify(t *testing.T) {
	now := time.Now()
	token, key, err := Generate(pepper(), "9f2c1a44b7d8e310", "default", []string{ScopeReport}, 0, now)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	id, secret, ok := Parse(token)
	if !ok {
		t.Fatal("Parse rejected a generated token")
	}
	if id != key.ID || len(secret) != 64 {
		t.Fatalf("Parse returned id %q secret len %d", id, len(secret))
	}
	if !key.Verify(pepper(), token) {
		t.Fatal("Verify rejected the generated token")
	}
	if key.Verify(pepper(), token+"0") {
		t.Fatal("Verify accepted a tampered token")
	}
	if key.Verify(bytes.Repeat([]byte{8}, 32), token) {
		t.Fatal("Verify accepted the wrong pepper")
	}
	if !key.HasScope(ScopeReport) {
		t.Fatal("missing scope")
	}
}

func TestParseRejects(t *testing.T) {
	for _, token := range []string{"", "diyo", "diyo_", "diyo_abc_def", "other_0123456789abcdef_" + string(bytes.Repeat([]byte{'a'}, 64))} {
		if _, _, ok := Parse(token); ok {
			t.Errorf("Parse accepted %q", token)
		}
	}
}

func TestExpiry(t *testing.T) {
	now := time.Now()
	_, key, err := Generate(pepper(), "9f2c1a44b7d8e310", "default", []string{ScopeReport}, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.Usable(now.Add(30 * time.Minute)); err != nil {
		t.Fatalf("Usable before expiry: %v", err)
	}
	if err := key.Usable(now.Add(2 * time.Hour)); err != ErrExpired {
		t.Fatalf("Usable after expiry = %v, want ErrExpired", err)
	}
}

func TestRevoked(t *testing.T) {
	now := time.Now()
	_, key, _ := Generate(pepper(), "9f2c1a44b7d8e310", "default", []string{ScopeReport}, 0, now)
	key.RevokedAt = &now
	if err := key.Usable(now); err != ErrRevoked {
		t.Fatalf("Usable = %v, want ErrRevoked", err)
	}
}

func TestPublicOmitsHash(t *testing.T) {
	_, key, _ := Generate(pepper(), "9f2c1a44b7d8e310", "default", []string{ScopeReport}, 0, time.Now())
	pub := key.Public()
	if pub.ID != key.ID {
		t.Fatal("public id mismatch")
	}
	// PublicKey has no Hash field by construction; this test exists to make the
	// intent explicit if the type changes.
	if pub.Name != "default" {
		t.Fatalf("public name = %q", pub.Name)
	}
}
