// Package authn owns the local administrator credential, the optional OIDC
// configuration and the admin session gate. OIDC discovery itself stays in
// oidcauth; this package only decides whether a request has a session and
// serves the local onboarding/login pages.
package authn

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/oidcauth"
	"github.com/hutchx86/diy-orchestrator/internal/websession"
)

const (
	sessionCookie = "diyo_session"
	csrfCookie    = "diyo_auth_csrf"
	roleAdmin     = "admin"
	minPassword   = 12
	pbkdf2Iter    = 600_000
	pbkdf2KeyLen  = 32

	// Failed password attempts per client before it must wait, and the
	// window they are counted in.
	maxLoginFailures = 5
	loginWindow      = 15 * time.Minute
	// maxConcurrentHashes caps simultaneous PBKDF2 runs, so a flood of
	// login posts cannot pin every CPU.
	maxConcurrentHashes = 2
	sessionTTL          = 24 * time.Hour
)

// OIDCConfig is the persisted provider configuration. Secrets never leave the
// auth file except to construct the provider.
type OIDCConfig struct {
	IssuerURL    string `json:"issuer_url"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RedirectURL  string `json:"redirect_url"`
}

type file struct {
	Username           string      `json:"username,omitempty"`
	PasswordHash       string      `json:"password_hash,omitempty"`
	LocalLoginDisabled bool        `json:"local_login_disabled,omitempty"`
	OIDC               *OIDCConfig `json:"oidc,omitempty"`
	// SessionGeneration invalidates every issued session when it changes:
	// password set or changed, local login toggled, credential reset.
	SessionGeneration uint64 `json:"session_generation,omitempty"`
	// RevokedSessions holds logged-out session IDs until their expiry.
	RevokedSessions map[string]time.Time `json:"revoked_sessions,omitempty"`
}

// Status is the safe settings-page view.
type Status struct {
	NeedsSetup     bool
	Username       string
	LocalDisabled  bool
	OIDCConfigured bool
	OIDCActive     bool
	OIDCManaged    bool
	OIDCIssuer     string
	OIDCClientID   string
	OIDCRedirect   string
	OIDCSecretSet  bool
}

// Manager owns the auth file and session checks.
type Logger func(event string, fields map[string]any)

type Manager struct {
	path       string
	sessionKey []byte
	secure     bool
	now        func() time.Time
	logger     Logger

	mu          sync.RWMutex
	cfg         file
	oidcActive  bool
	oidcManaged bool

	loginPage *template.Template
	setupPage *template.Template

	// setupCode must accompany the first-run setup form. It is printed to
	// the log only, so reaching /auth/setup over the network is not enough.
	setupCode string

	failMu   sync.Mutex
	failures map[string]*failureWindow
	hashSem  chan struct{}
}

type failureWindow struct {
	count int
	start time.Time
}

func New(path string, sessionKey []byte, secure bool) (*Manager, error) {
	if path == "" {
		return nil, errors.New("authn: auth file path is required")
	}
	if len(sessionKey) < 32 {
		return nil, errors.New("authn: session key must be at least 32 bytes")
	}
	m := &Manager{
		path:       path,
		sessionKey: sessionKey,
		secure:     secure,
		now:        time.Now,
		loginPage:  template.Must(template.New("login").Parse(loginTemplate)),
		setupPage:  template.Must(template.New("setup").Parse(setupTemplate)),
		failures:   make(map[string]*failureWindow),
		hashSem:    make(chan struct{}, maxConcurrentHashes),
	}
	if err := m.load(); err != nil {
		return nil, err
	}
	if m.NeedsSetup() {
		if err := m.newSetupCode(); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// SetupCode returns the one-time code the first-run form requires, or "" once
// an administrator exists. The caller prints it to the operator's log.
func (m *Manager) SetupCode() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.setupCode
}

func (m *Manager) newSetupCode() error {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	code := fmt.Sprintf("%x-%x-%x-%x", b[0:2], b[2:4], b[4:6], b[6:8])
	m.mu.Lock()
	m.setupCode = code
	m.mu.Unlock()
	return nil
}

func (m *Manager) SetLogger(logger Logger) { m.logger = logger }

func (m *Manager) log(event, username string) {
	if m.logger == nil {
		return
	}
	m.logger(event, map[string]any{"actor": username})
}

func (m *Manager) load() error {
	data, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("authn: read auth file: %w", err)
	}
	var cfg file
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("authn: parse auth file: %w", err)
	}
	m.cfg = cfg
	return nil
}

func (m *Manager) saveLocked() error {
	data, err := json.MarshalIndent(m.cfg, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(m.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".auth-*.json.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, m.path)
}

func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := Status{
		NeedsSetup:     m.cfg.Username == "" || m.cfg.PasswordHash == "",
		Username:       m.cfg.Username,
		LocalDisabled:  m.cfg.LocalLoginDisabled,
		OIDCConfigured: m.cfg.OIDC != nil,
		OIDCActive:     m.oidcActive,
		OIDCManaged:    m.oidcManaged,
	}
	if m.cfg.OIDC != nil {
		s.OIDCIssuer = m.cfg.OIDC.IssuerURL
		s.OIDCClientID = m.cfg.OIDC.ClientID
		s.OIDCRedirect = m.cfg.OIDC.RedirectURL
		s.OIDCSecretSet = m.cfg.OIDC.ClientSecret != ""
	}
	return s
}

func (m *Manager) OIDCConfig() *OIDCConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cfg.OIDC == nil {
		return nil
	}
	cp := *m.cfg.OIDC
	return &cp
}

func (m *Manager) SetOIDCActive(active bool) {
	m.mu.Lock()
	m.oidcActive = active
	m.mu.Unlock()
}

func (m *Manager) SetOIDCManaged(managed bool) {
	m.mu.Lock()
	m.oidcManaged = managed
	m.mu.Unlock()
}

func (m *Manager) NeedsSetup() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.Username == "" || m.cfg.PasswordHash == ""
}

// ClearLocalPassword removes the local credential and reopens onboarding. It
// leaves the OIDC configuration and every other state file untouched.
func (m *Manager) ClearLocalPassword() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.Username = ""
	m.cfg.PasswordHash = ""
	m.cfg.LocalLoginDisabled = false
	m.cfg.SessionGeneration++
	if err := m.saveLocked(); err != nil {
		return err
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	m.setupCode = fmt.Sprintf("%x-%x-%x-%x", b[0:2], b[2:4], b[4:6], b[6:8])
	return nil
}

// SetPassword sets the local credential and ends every existing session.
func (m *Manager) SetPassword(username, password string) error {
	return m.setPassword(username, password, false)
}

// setPassword with initial set refuses to overwrite an existing credential,
// so two racing first-run submissions cannot both succeed.
func (m *Manager) setPassword(username, password string, initial bool) error {
	username = strings.TrimSpace(username)
	if len(username) < 3 {
		return errors.New("username must be at least 3 characters")
	}
	if len(password) < minPassword {
		return fmt.Errorf("password must be at least %d characters", minPassword)
	}
	hash, err := m.hash(password)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if initial && m.cfg.Username != "" && m.cfg.PasswordHash != "" {
		return errSetupDone
	}
	m.cfg.Username = username
	m.cfg.PasswordHash = hash
	m.cfg.SessionGeneration++
	if err := m.saveLocked(); err != nil {
		return err
	}
	m.setupCode = ""
	return nil
}

var errSetupDone = errors.New("an administrator already exists")

// hash and verify run PBKDF2 under the concurrency cap.
func (m *Manager) hash(password string) (string, error) {
	m.hashSem <- struct{}{}
	defer func() { <-m.hashSem }()
	return hashPassword(password)
}

func (m *Manager) verify(encoded, password string) bool {
	m.hashSem <- struct{}{}
	defer func() { <-m.hashSem }()
	return verifyPassword(encoded, password)
}

// throttled reports whether client has used up its failed attempts.
func (m *Manager) throttled(client string) bool {
	m.failMu.Lock()
	defer m.failMu.Unlock()
	f := m.failures[client]
	if f == nil {
		return false
	}
	if m.now().Sub(f.start) > loginWindow {
		delete(m.failures, client)
		return false
	}
	return f.count >= maxLoginFailures
}

func (m *Manager) recordFailure(client string) {
	m.failMu.Lock()
	defer m.failMu.Unlock()
	now := m.now()
	if len(m.failures) > 10000 {
		for k, f := range m.failures {
			if now.Sub(f.start) > loginWindow {
				delete(m.failures, k)
			}
		}
	}
	f := m.failures[client]
	if f == nil || now.Sub(f.start) > loginWindow {
		f = &failureWindow{start: now}
		m.failures[client] = f
	}
	f.count++
}

func (m *Manager) clearFailures(client string) {
	m.failMu.Lock()
	delete(m.failures, client)
	m.failMu.Unlock()
}

func clientHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (m *Manager) ChangePassword(current, password string) error {
	m.mu.RLock()
	username, hash := m.cfg.Username, m.cfg.PasswordHash
	m.mu.RUnlock()
	if !m.verify(hash, current) {
		return errors.New("current password is incorrect")
	}
	return m.SetPassword(username, password)
}

func (m *Manager) SetLocalDisabled(disabled bool, oidcActive bool) error {
	if disabled && !oidcActive {
		return errors.New("enable and activate OIDC before disabling local login")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.LocalLoginDisabled != disabled {
		m.cfg.SessionGeneration++
	}
	m.cfg.LocalLoginDisabled = disabled
	return m.saveLocked()
}

func (m *Manager) SaveOIDC(cfg OIDCConfig) error {
	if !validURL(cfg.IssuerURL) || !validURL(cfg.RedirectURL) {
		return errors.New("OIDC issuer and redirect URL must be HTTPS or loopback HTTP")
	}
	if strings.TrimSpace(cfg.ClientID) == "" {
		return errors.New("OIDC client ID is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if cfg.ClientSecret == "" && m.cfg.OIDC != nil {
		cfg.ClientSecret = m.cfg.OIDC.ClientSecret
	}
	if cfg.ClientSecret == "" {
		return errors.New("OIDC client secret is required")
	}
	m.cfg.OIDC = &cfg
	return m.saveLocked()
}

func validURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iter, pbkdf2KeyLen)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iter,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	var iter int
	if _, err := fmt.Sscanf(parts[1], "%d", &iter); err != nil || iter < 1 || iter > 2_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// Register installs the local setup, login and logout routes on a mux.
func (m *Manager) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", m.loginPageHandler)
	mux.HandleFunc("POST /auth/login", m.loginPostHandler)
	mux.HandleFunc("GET /auth/setup", m.setupPageHandler)
	mux.HandleFunc("POST /auth/setup", m.setupPostHandler)
	mux.HandleFunc("GET /auth/logout", m.logoutHandler)
	mux.HandleFunc("POST /auth/logout", m.logoutHandler)
}

// Handler serves the same routes as a standalone handler (used by tests).
func (m *Manager) Handler() http.Handler {
	mux := http.NewServeMux()
	m.Register(mux)
	return mux
}

func (m *Manager) loginPageHandler(w http.ResponseWriter, r *http.Request) {
	m.renderPage(w, r, m.loginPage, pageData{
		Title: "Sign in", OIDC: m.Status().OIDCActive,
		LocalDisabled: m.Status().LocalDisabled,
	})
}

func (m *Manager) loginPostHandler(w http.ResponseWriter, r *http.Request) {
	if !m.checkCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	status := m.Status()
	if status.LocalDisabled {
		http.Error(w, "local login is disabled", http.StatusForbidden)
		return
	}
	client := clientHost(r)
	if m.throttled(client) {
		m.log("admin_login_throttled", strings.TrimSpace(r.FormValue("username")))
		w.Header().Set("Retry-After", fmt.Sprint(int(loginWindow.Seconds())))
		http.Error(w, "too many failed sign-in attempts; try again later", http.StatusTooManyRequests)
		return
	}
	m.mu.RLock()
	username, hash := m.cfg.Username, m.cfg.PasswordHash
	m.mu.RUnlock()
	formUser := strings.TrimSpace(r.FormValue("username"))
	formPass := r.FormValue("password")
	// Verify even for a wrong username, so timing does not reveal it.
	passOK := m.verify(hash, formPass)
	if username == "" || formUser != username || !passOK {
		m.recordFailure(client)
		m.log("admin_login_failed", formUser)
		m.renderPage(w, r, m.loginPage, pageData{
			Title: "Sign in", Username: formUser, Error: "Invalid username or password.",
			OIDC: m.Status().OIDCActive, LocalDisabled: status.LocalDisabled,
		})
		return
	}
	m.clearFailures(client)
	m.log("admin_login", username)
	m.setSession(w, username, "")
	http.Redirect(w, r, "/", http.StatusFound)
}

func (m *Manager) setupPageHandler(w http.ResponseWriter, r *http.Request) {
	if !m.NeedsSetup() {
		http.Redirect(w, r, "/auth/login", http.StatusFound)
		return
	}
	m.renderPage(w, r, m.setupPage, pageData{Title: "Create administrator"})
}

func (m *Manager) setupPostHandler(w http.ResponseWriter, r *http.Request) {
	if !m.NeedsSetup() {
		http.Redirect(w, r, "/auth/login", http.StatusFound)
		return
	}
	if !m.checkCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	client := clientHost(r)
	if m.throttled(client) {
		http.Error(w, "too many failed setup attempts; try again later", http.StatusTooManyRequests)
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	confirm := r.FormValue("confirm")
	code := strings.TrimSpace(r.FormValue("setup_code"))
	want := m.SetupCode()
	if want == "" || subtle.ConstantTimeCompare([]byte(code), []byte(want)) != 1 {
		m.recordFailure(client)
		m.log("admin_setup_denied", username)
		m.renderPage(w, r, m.setupPage, pageData{Title: "Create administrator", Username: username,
			Error: "The setup code does not match. It is printed in the orchestrator log at startup."})
		return
	}
	if password != confirm {
		m.renderPage(w, r, m.setupPage, pageData{Title: "Create administrator", Username: username, Error: "Passwords do not match."})
		return
	}
	if err := m.setPassword(username, password, true); err != nil {
		if errors.Is(err, errSetupDone) {
			http.Redirect(w, r, "/auth/login", http.StatusFound)
			return
		}
		m.renderPage(w, r, m.setupPage, pageData{Title: "Create administrator", Username: username, Error: err.Error()})
		return
	}
	m.clearFailures(client)
	m.log("admin_setup", username)
	m.setSession(w, username, "")
	http.Redirect(w, r, "/", http.StatusFound)
}

func (m *Manager) logoutHandler(w http.ResponseWriter, r *http.Request) {
	if s, ok := m.session(r); ok {
		if err := m.revoke(s); err != nil {
			http.Error(w, "could not end the session", http.StatusInternalServerError)
			return
		}
		m.log("admin_logout", s.Subject)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: m.secure, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/auth/login", http.StatusFound)
}

// LoginPageHandler lets the web server redirect to the setup page when needed.
func (m *Manager) LoginPageHandler(w http.ResponseWriter, r *http.Request) {
	if m.NeedsSetup() {
		http.Redirect(w, r, "/auth/setup", http.StatusFound)
		return
	}
	m.loginPageHandler(w, r)
}

// NewSessionValue signs a session for subject with a fresh ID and the current
// generation. OIDC sign-in uses it too, so every session can be revoked.
func (m *Manager) NewSessionValue(subject, email string) (string, error) {
	id, err := randomToken()
	if err != nil {
		return "", err
	}
	m.mu.RLock()
	gen := m.cfg.SessionGeneration
	m.mu.RUnlock()
	return websession.Sign(m.sessionKey, websession.Session{
		ID: id, Generation: gen, Subject: subject, Email: email,
		Expiry: m.now().Add(sessionTTL),
	})
}

// IssueSession sets the session cookie for an authenticated subject.
func (m *Manager) IssueSession(w http.ResponseWriter, subject, email string) error {
	value, err := m.NewSessionValue(subject, email)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", HttpOnly: true,
		Secure: m.secure, SameSite: http.SameSiteLaxMode,
		MaxAge: int(sessionTTL.Seconds()),
	})
	return nil
}

func (m *Manager) setSession(w http.ResponseWriter, username, email string) {
	if err := m.IssueSession(w, username, email); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

func (m *Manager) session(r *http.Request) (websession.Session, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return websession.Session{}, false
	}
	s, err := websession.Parse(m.sessionKey, c.Value)
	if err != nil || s.ID == "" {
		return websession.Session{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if s.Generation != m.cfg.SessionGeneration {
		return websession.Session{}, false
	}
	if _, revoked := m.cfg.RevokedSessions[s.ID]; revoked {
		return websession.Session{}, false
	}
	return s, true
}

// revoke records a logged-out session until it would have expired anyway.
func (m *Manager) revoke(s websession.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if m.cfg.RevokedSessions == nil {
		m.cfg.RevokedSessions = make(map[string]time.Time)
	}
	for id, exp := range m.cfg.RevokedSessions {
		if now.After(exp) {
			delete(m.cfg.RevokedSessions, id)
		}
	}
	m.cfg.RevokedSessions[s.ID] = s.Expiry
	return m.saveLocked()
}

func (m *Manager) Middleware(next http.Handler) http.Handler {
	return m.require(next, false)
}

func (m *Manager) APIMiddleware(next http.Handler) http.Handler {
	return m.require(next, true)
}

func (m *Manager) require(next http.Handler, api bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.NeedsSetup() {
			if api {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"setup_required","message":"administrator setup required"}}`))
				return
			}
			http.Redirect(w, r, "/auth/setup", http.StatusFound)
			return
		}
		if s, ok := m.session(r); ok {
			next.ServeHTTP(w, r.WithContext(oidcauth.WithSession(r.Context(), s)))
			return
		}
		if api {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("WWW-Authenticate", `Bearer realm="diy-orchestrator"`)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"authentication required"}}`))
			return
		}
		http.Redirect(w, r, "/auth/login", http.StatusFound)
	})
}

type pageData struct {
	Title         string
	Username      string
	Error         string
	CSRF          string
	OIDC          bool
	LocalDisabled bool
}

func (m *Manager) renderPage(w http.ResponseWriter, r *http.Request, tmpl *template.Template, data pageData) {
	token, err := m.csrfToken(w, r)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	data.CSRF = token
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := tmpl.Execute(w, data); err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
	}
}

func (m *Manager) csrfToken(w http.ResponseWriter, r *http.Request) (string, error) {
	if c, err := r.Cookie(csrfCookie); err == nil && len(c.Value) >= 32 {
		return c.Value, nil
	}
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookie, Value: token, Path: "/auth", HttpOnly: true,
		Secure: m.secure, SameSite: http.SameSiteLaxMode, MaxAge: 600,
	})
	return token, nil
}

func (m *Manager) checkCSRF(r *http.Request) bool {
	if err := r.ParseForm(); err != nil {
		return false
	}
	c, err := r.Cookie(csrfCookie)
	if err != nil || c.Value == "" {
		return false
	}
	got := r.PostFormValue("csrf")
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(c.Value)) == 1
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

const loginTemplate = `<!doctype html>
<html lang="en" data-theme="dark">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sign in - diy suite</title>
<link rel="stylesheet" href="/static/app.css">
</head>
<body class="auth-body">
<main class="auth-shell">
<section class="panel auth-card">
<div class="brand auth-brand"><div class="mark">di</div><div><b>diy suite</b><span>orchestrator</span></div></div>
<h1>Sign in</h1>
{{if .Error}}<div class="alert bad">{{.Error}}</div>{{end}}
{{if not .LocalDisabled}}
<form method="post" action="/auth/login">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label>Username<input name="username" value="{{.Username}}" autocomplete="username" required autofocus></label>
<label>Password<input name="password" type="password" autocomplete="current-password" required></label>
<button class="btn primary" type="submit">Sign in</button>
</form>
{{else}}
<p class="hint">Local login is disabled. Use the OIDC provider.</p>
{{end}}
{{if .OIDC}}<p class="auth-separator">or</p><a class="btn" href="/auth/oidc">Sign in with OIDC</a>{{end}}
</section>
</main>
</body>
</html>`

const setupTemplate = `<!doctype html>
<html lang="en" data-theme="dark">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Set up administrator - diy suite</title>
<link rel="stylesheet" href="/static/app.css">
</head>
<body class="auth-body">
<main class="auth-shell">
<section class="panel auth-card">
<div class="brand auth-brand"><div class="mark">di</div><div><b>diy suite</b><span>orchestrator</span></div></div>
<h1>Create administrator</h1>
<p class="hint">This is the first local account for the orchestrator. It is stored as a salted password hash in the state directory.</p>
{{if .Error}}<div class="alert bad">{{.Error}}</div>{{end}}
<form method="post" action="/auth/setup">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label>Setup code<input name="setup_code" autocomplete="off" required autofocus placeholder="xxxx-xxxx-xxxx-xxxx"></label>
<p class="hint">The orchestrator prints this one-time code to its log at startup.</p>
<label>Username<input name="username" value="{{.Username}}" autocomplete="username" required></label>
<label>Password<input name="password" type="password" autocomplete="new-password" minlength="12" required></label>
<label>Confirm password<input name="confirm" type="password" autocomplete="new-password" minlength="12" required></label>
<button class="btn primary" type="submit">Create administrator</button>
</form>
</section>
</main>
</body>
</html>`
