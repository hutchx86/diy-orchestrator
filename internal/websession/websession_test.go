package websession

import (
	"testing"
	"time"
)

func TestSignParse(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	s := Session{Subject: "user-1", Email: "a@example.net", Expiry: time.Now().Add(time.Hour)}
	value, err := Sign(key, s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(key, value)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subject != s.Subject || got.Email != s.Email {
		t.Fatalf("round trip = %+v", got)
	}
}

func TestTamper(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	value, _ := Sign(key, Session{Subject: "user-1", Expiry: time.Now().Add(time.Hour)})
	if _, err := Parse(key, value+"x"); err == nil {
		t.Fatal("accepted a tampered cookie")
	}
	if _, err := Parse([]byte("fedcba9876543210fedcba9876543210"), value); err == nil {
		t.Fatal("accepted the wrong key")
	}
}

func TestExpired(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	value, _ := Sign(key, Session{Subject: "user-1", Expiry: time.Now().Add(-time.Minute)})
	if _, err := Parse(key, value); err == nil {
		t.Fatal("accepted an expired session")
	}
}
