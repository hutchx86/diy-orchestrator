package oidcauth

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestLoginHandlerUsesStateNonceAndPKCE(t *testing.T) {
	a := &Authenticator{
		cfg: Config{SessionKey: bytes.Repeat([]byte{9}, 32)},
		oauth2: oauth2.Config{
			ClientID: "client",
			Endpoint: oauth2.Endpoint{AuthURL: "https://id.example/authorize"},
		},
	}
	rr := httptest.NewRecorder()
	a.LoginHandler(rr, httptest.NewRequest(http.MethodGet, "https://orchestrator.example/auth/oidc", nil))
	if rr.Code != http.StatusFound {
		t.Fatalf("status = %d", rr.Code)
	}
	location := rr.Header().Get("Location")
	for _, want := range []string{"code_challenge=", "code_challenge_method=S256", "nonce=", "state="} {
		if !strings.Contains(location, want) {
			t.Errorf("authorize URL missing %q: %s", want, location)
		}
	}
	cookies := rr.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != stateCookieName {
		t.Fatalf("cookies = %+v", cookies)
	}
	login, err := a.parseLoginState(cookies[0].Value)
	if err != nil {
		t.Fatalf("parseLoginState: %v", err)
	}
	if login.State == "" || login.Nonce == "" || login.Verifier == "" {
		t.Fatalf("login state = %+v", login)
	}
	if strings.Contains(location, login.Verifier) {
		t.Fatal("PKCE verifier leaked into the authorize URL")
	}
}

func TestLoginStateRejectsTamperingAndExpiry(t *testing.T) {
	a := &Authenticator{cfg: Config{SessionKey: bytes.Repeat([]byte{9}, 32)}}
	value, err := a.signLoginState(loginState{
		State: "state", Nonce: "nonce", Verifier: "verifier",
		Expires: time.Now().Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.parseLoginState(value + "x"); err == nil {
		t.Fatal("tampered state was accepted")
	}
	expired, err := a.signLoginState(loginState{
		State: "state", Nonce: "nonce", Verifier: "verifier",
		Expires: time.Now().Add(-time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.parseLoginState(expired); err == nil {
		t.Fatal("expired state was accepted")
	}
}

func TestEmailAllowlist(t *testing.T) {
	open := &Authenticator{}
	if !open.emailAllowed("") {
		t.Fatal("empty allowlist rejected an account")
	}
	a := &Authenticator{cfg: Config{
		AllowedEmails:  []string{"admin@example.com"},
		AllowedDomains: []string{"@example.net"},
	}}
	for email, want := range map[string]bool{
		"admin@example.com": true,
		"ADMIN@EXAMPLE.COM": true,
		"user@example.net":  true,
		"user@example.org":  false,
		"":                  false,
	} {
		if got := a.emailAllowed(email); got != want {
			t.Errorf("emailAllowed(%q) = %v, want %v", email, got, want)
		}
	}
}

func TestNewValidatesBeforeDiscovery(t *testing.T) {
	cases := []Config{
		{},
		{IssuerURL: "https://id.example", ClientID: "c", ClientSecret: "s"},
		{IssuerURL: "https://id.example", ClientID: "c", ClientSecret: "s", RedirectURL: "https://x/cb"},
	}
	for i, cfg := range cases {
		if _, err := New(context.Background(), cfg); err == nil {
			t.Errorf("case %d: expected an error", i)
		}
	}
}
