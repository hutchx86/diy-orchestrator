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
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/hutchx86/diy-orchestrator/internal/websession"
)

// Config configures one Authentik application.
type Config struct {
	IssuerURL    string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	SessionKey   []byte
	CookieName   string
	CookieSecure bool
}

const stateCookieName = "diyo_oauth_state"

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
			Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
		},
	}, nil
}

// LoginHandler starts the authorization-code flow with a random state value.
func (a *Authenticator) LoginHandler(w http.ResponseWriter, r *http.Request) {
	state, err := randomState()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookieName,
		Value:    state,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((10 * time.Minute).Seconds()),
	})
	http.Redirect(w, r, a.oauth2.AuthCodeURL(state), http.StatusFound)
}

// CallbackHandler validates the state, exchanges the code and mints a session.
func (a *Authenticator) CallbackHandler(w http.ResponseWriter, r *http.Request) {
	stateCookie, err := r.Cookie(stateCookieName)
	if err != nil || r.URL.Query().Get("state") != stateCookie.Value {
		http.Error(w, "invalid OAuth state", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: stateCookieName, Path: "/", MaxAge: -1})

	token, err := a.oauth2.Exchange(r.Context(), r.URL.Query().Get("code"))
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

	var claims struct {
		Email string `json:"email"`
	}
	_ = idToken.Claims(&claims)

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

func randomState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
