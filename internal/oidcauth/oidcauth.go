// Package oidcauth makes the orchestrator an OIDC relying party. Authentik is
// the intended provider. The package is dormant until all four OIDC settings
// are supplied, which keeps local testing simple.
//
// Authentik note: select an explicit Signing Key on the provider. Leaving it
// blank can produce tokens the verifier cannot check, and the failure surfaces
// only at callback time.
package oidcauth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/hutchx86/diy-orchestrator/internal/websession"
)

// Config configures one Authentik application.
type Config struct {
	IssuerURL      string
	ClientID       string
	ClientSecret   string
	RedirectURL    string
	SessionKey     []byte
	CookieName     string
	CookieSecure   bool
	AllowedEmails  []string
	AllowedDomains []string
	// AllowUnverifiedEmail accepts a provider identity whose email is not
	// asserted as verified. Off by default: an IdP that lets users set an
	// arbitrary email would otherwise let them claim another address.
	AllowUnverifiedEmail bool
	// Sessions mints the session cookie after a successful callback. When
	// set (the normal case), OIDC sessions share the local manager's
	// generation and revocation. Nil keeps the standalone cookie.
	Sessions SessionIssuer
}

// SessionIssuer creates the orchestrator session for an authenticated user.
type SessionIssuer interface {
	IssueSession(w http.ResponseWriter, subject, email string) error
}

// OIDCProvisioner maps a provider identity to a local user ID. When the
// session issuer implements it, the callback provisions or updates the account
// and signs the session with that local ID instead of the provider subject.
type OIDCProvisioner interface {
	ProvisionOIDC(subject, email, name string, groups []string, emailVerified bool) (string, error)
}

const stateCookieName = "diyo_oauth_state"

type loginState struct {
	State    string    `json:"state"`
	Nonce    string    `json:"nonce"`
	Verifier string    `json:"verifier"`
	Expires  time.Time `json:"expires"`
}

var errInvalidLoginState = errors.New("oidcauth: invalid login state")

// Authenticator is the relying party.
type Authenticator struct {
	cfg      Config
	verifier *oidc.IDTokenVerifier
	oauth2   oauth2.Config
}

// New performs OIDC discovery. The issuer must be reachable at startup.
func New(ctx context.Context, cfg Config) (*Authenticator, error) {
	if cfg.IssuerURL == "" || cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.RedirectURL == "" {
		return nil, fmt.Errorf("oidcauth: issuer, client id, client secret and redirect URL are required")
	}
	if len(cfg.SessionKey) < 32 {
		return nil, fmt.Errorf("oidcauth: session key must be at least 32 bytes")
	}
	if cfg.CookieName == "" {
		cfg.CookieName = "diyo_session"
	}
	cfg.AllowedEmails = cleanList(cfg.AllowedEmails)
	cfg.AllowedDomains = cleanList(cfg.AllowedDomains)
	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("oidcauth: discover %s: %w", cfg.IssuerURL, err)
	}
	return &Authenticator{
		cfg:      cfg,
		verifier: provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		oauth2: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			Endpoint:     provider.Endpoint(),
			Scopes:       []string{oidc.ScopeOpenID, "profile", "email", "groups"},
		},
	}, nil
}

// LoginHandler starts the authorization-code flow with state, nonce and PKCE.
func (a *Authenticator) LoginHandler(w http.ResponseWriter, r *http.Request) {
	state, err := randomToken()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	nonce, err := randomToken()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	verifier, err := randomToken()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	value, err := a.signLoginState(loginState{
		State: state, Nonce: nonce, Verifier: verifier,
		Expires: time.Now().Add(10 * time.Minute),
	})
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((10 * time.Minute).Seconds()),
	})
	http.Redirect(w, r, a.oauth2.AuthCodeURL(state,
		oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.S256ChallengeOption(verifier),
	), http.StatusFound)
}

// CallbackHandler validates the state, exchanges the code and mints a session.
func (a *Authenticator) CallbackHandler(w http.ResponseWriter, r *http.Request) {
	stateCookie, err := r.Cookie(stateCookieName)
	if err != nil {
		http.Error(w, "invalid OAuth state", http.StatusBadRequest)
		return
	}
	login, err := a.parseLoginState(stateCookie.Value)
	if err != nil || r.URL.Query().Get("state") != login.State {
		http.Error(w, "invalid OAuth state", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: stateCookieName, Path: "/", MaxAge: -1})

	token, err := a.oauth2.Exchange(r.Context(), r.URL.Query().Get("code"), oauth2.VerifierOption(login.Verifier))
	if err != nil {
		log.Printf("oidcauth: token exchange failed: %v", err)
		http.Error(w, "token exchange failed", http.StatusBadGateway)
		return
	}
	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok {
		log.Printf("oidcauth: token response had no id_token")
		http.Error(w, "no id_token in token response", http.StatusBadGateway)
		return
	}
	idToken, err := a.verifier.Verify(r.Context(), rawIDToken)
	if err != nil {
		log.Printf("oidcauth: id_token verification failed: %v", err)
		http.Error(w, "id_token verification failed", http.StatusUnauthorized)
		return
	}
	if idToken.Nonce != login.Nonce {
		log.Printf("oidcauth: id_token nonce mismatch")
		http.Error(w, "id_token nonce mismatch", http.StatusUnauthorized)
		return
	}

	var claims struct {
		Email             string   `json:"email"`
		EmailVerified     *bool    `json:"email_verified"`
		Name              string   `json:"name"`
		PreferredUsername string   `json:"preferred_username"`
		Groups            []string `json:"groups"`
	}
	if err := idToken.Claims(&claims); err != nil {
		log.Printf("oidcauth: id_token claims: %v", err)
		http.Error(w, "id_token claims are invalid", http.StatusUnauthorized)
		return
	}
	if !a.emailAllowed(claims.Email) {
		log.Printf("oidcauth: account %q is not allowed", claims.Email)
		http.Error(w, "account is not allowed", http.StatusForbidden)
		return
	}
	if !a.cfg.AllowUnverifiedEmail && (claims.EmailVerified == nil || !*claims.EmailVerified) {
		log.Printf("oidcauth: account %q has no verified email", claims.Email)
		http.Error(w, "the provider did not verify this email address", http.StatusForbidden)
		return
	}
	if a.cfg.Sessions != nil {
		subject := idToken.Subject
		if provisioner, ok := a.cfg.Sessions.(OIDCProvisioner); ok {
			userID, err := provisioner.ProvisionOIDC(idToken.Subject, claims.Email, claims.Name, claims.Groups, claims.EmailVerified != nil && *claims.EmailVerified)
			if err != nil {
				log.Printf("oidcauth: provision %q: %v", claims.Email, err)
				http.Error(w, "this account could not be provisioned", http.StatusForbidden)
				return
			}
			subject = userID
		}
		if err := a.cfg.Sessions.IssueSession(w, subject, claims.Email); err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	session := websession.Session{
		Subject: idToken.Subject,
		Email:   claims.Email,
		Expiry:  time.Now().Add(24 * time.Hour),
	}
	value, err := websession.Sign(a.cfg.SessionKey, session)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     a.cfg.CookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((24 * time.Hour).Seconds()),
	})
	http.Redirect(w, r, "/", http.StatusFound)
}

// LogoutHandler clears the local session cookie.
func (a *Authenticator) LogoutHandler(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: a.cfg.CookieName, Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/", http.StatusFound)
}

type sessionContextKey struct{}

// Middleware redirects browser requests to the login page.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return a.require(next, false)
}

// APIMiddleware answers unauthenticated JSON requests with 401, not a redirect.
func (a *Authenticator) APIMiddleware(next http.Handler) http.Handler {
	return a.require(next, true)
}

func (a *Authenticator) require(next http.Handler, api bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(a.cfg.CookieName)
		if err != nil {
			a.reject(w, r, api)
			return
		}
		session, err := websession.Parse(a.cfg.SessionKey, cookie.Value)
		if err != nil {
			a.reject(w, r, api)
			return
		}
		ctx := context.WithValue(r.Context(), sessionContextKey{}, session)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *Authenticator) reject(w http.ResponseWriter, r *http.Request, api bool) {
	if api {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("WWW-Authenticate", `Bearer realm="diy-orchestrator"`)
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]string{"code": "unauthorized", "message": "authentication required"},
		})
		return
	}
	http.Redirect(w, r, "/auth/login", http.StatusFound)
}

// WithSession attaches an authenticated session for downstream handlers.
// Local auth uses this so the shared CSRF and account view see the session.
func WithSession(ctx context.Context, s websession.Session) context.Context {
	return context.WithValue(ctx, sessionContextKey{}, s)
}

// SessionFromContext returns the authenticated session.
func SessionFromContext(ctx context.Context) (websession.Session, bool) {
	s, ok := ctx.Value(sessionContextKey{}).(websession.Session)
	return s, ok
}

func (a *Authenticator) restricted() bool {
	return len(a.cfg.AllowedEmails) > 0 || len(a.cfg.AllowedDomains) > 0
}

func (a *Authenticator) emailAllowed(email string) bool {
	if !a.restricted() {
		return true
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false
	}
	for _, allowed := range a.cfg.AllowedEmails {
		if strings.EqualFold(email, allowed) {
			return true
		}
	}
	_, domain, ok := strings.Cut(email, "@")
	if !ok {
		return false
	}
	for _, allowed := range a.cfg.AllowedDomains {
		if strings.EqualFold(domain, strings.TrimPrefix(strings.ToLower(allowed), "@")) {
			return true
		}
	}
	return false
}

func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (a *Authenticator) signLoginState(s loginState) (string, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, a.cfg.SessionKey)
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(data) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (a *Authenticator) parseLoginState(value string) (loginState, error) {
	dataPart, sigPart, ok := strings.Cut(value, ".")
	if !ok {
		return loginState{}, errInvalidLoginState
	}
	data, err := base64.RawURLEncoding.DecodeString(dataPart)
	if err != nil {
		return loginState{}, errInvalidLoginState
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return loginState{}, errInvalidLoginState
	}
	mac := hmac.New(sha256.New, a.cfg.SessionKey)
	mac.Write(data)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return loginState{}, errInvalidLoginState
	}
	var s loginState
	if err := json.Unmarshal(data, &s); err != nil {
		return loginState{}, errInvalidLoginState
	}
	if s.State == "" || s.Nonce == "" || s.Verifier == "" || time.Now().After(s.Expires) {
		return loginState{}, errInvalidLoginState
	}
	return s, nil
}
