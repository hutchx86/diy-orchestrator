package oidcauth

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type recordingIssuer struct {
	subject, email string
	provisioned    bool
	groups         []string
	name           string
	verified       bool
}

func (r *recordingIssuer) IssueSession(w http.ResponseWriter, subject, email string) error {
	r.subject, r.email = subject, email
	return nil
}

func (r *recordingIssuer) ProvisionOIDC(subject, email, name string, groups []string, emailVerified bool) (string, error) {
	r.provisioned = true
	r.groups = append([]string(nil), groups...)
	r.name = name
	r.verified = emailVerified
	return subject, nil
}

// signRS256 builds a compact JWT by hand so the test needs no JOSE library.
func signRS256(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signing := enc(map[string]string{"alg": "RS256", "typ": "JWT"}) + "." + enc(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func runCallback(t *testing.T, cfg Config, verified any) (*httptest.ResponseRecorder, *recordingIssuer) {
	t.Helper()
	const issuer = "https://id.example"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var nonce string
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := map[string]any{
			"iss": issuer, "aud": "client", "sub": "user-1", "nonce": nonce,
			"email": "admin@example.com", "name": "Admin User",
			"groups": []string{"team-a", "admins"},
			"iat":    time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		}
		if verified != nil {
			claims["email_verified"] = verified
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at", "token_type": "Bearer", "expires_in": 3600,
			"id_token": signRS256(t, key, claims),
		})
	}))
	t.Cleanup(tokenSrv.Close)

	sessions := &recordingIssuer{}
	cfg.SessionKey = bytes.Repeat([]byte{9}, 32)
	cfg.AllowedEmails = []string{"admin@example.com"}
	cfg.Sessions = sessions
	a := &Authenticator{
		cfg: cfg,
		verifier: oidc.NewVerifier(issuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}},
			&oidc.Config{ClientID: "client"}),
		oauth2: oauth2.Config{
			ClientID: "client", ClientSecret: "secret", RedirectURL: "https://orch.example/auth/callback",
			Endpoint: oauth2.Endpoint{AuthURL: issuer + "/authorize", TokenURL: tokenSrv.URL},
		},
	}
	value, err := a.signLoginState(loginState{State: "st", Nonce: "n-1", Verifier: "v-1", Expires: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	nonce = "n-1"
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?"+url.Values{"state": {"st"}, "code": {"c"}}.Encode(), nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: value})
	rr := httptest.NewRecorder()
	a.CallbackHandler(rr, req)
	return rr, sessions
}

func TestCallbackRequiresVerifiedEmailForAllowlist(t *testing.T) {
	for name, tc := range map[string]struct {
		verified   any
		allowUnver bool
		wantCode   int
	}{
		"verified":            {true, false, http.StatusFound},
		"unverified":          {false, false, http.StatusForbidden},
		"claim missing":       {nil, false, http.StatusForbidden},
		"unverified, allowed": {false, true, http.StatusFound},
	} {
		t.Run(name, func(t *testing.T) {
			rr, sessions := runCallback(t, Config{AllowUnverifiedEmail: tc.allowUnver}, tc.verified)
			if rr.Code != tc.wantCode {
				t.Fatalf("callback = %d: %s", rr.Code, rr.Body.String())
			}
			issued := sessions.subject != ""
			if issued != (tc.wantCode == http.StatusFound) {
				t.Fatalf("session issued = %v, want %v", issued, tc.wantCode == http.StatusFound)
			}
			if issued && (sessions.subject != "user-1" || sessions.email != "admin@example.com") {
				t.Fatalf("session = %+v", sessions)
			}
			if issued && (!sessions.provisioned || len(sessions.groups) != 2 || sessions.name != "Admin User") {
				t.Fatalf("provisioning = %+v", sessions)
			}
		})
	}
}
