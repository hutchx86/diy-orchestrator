package main

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/netpolicy"
)

// config is the whole runtime configuration. It comes from a .env file or the
// process environment; there are no command-line flags.
type config struct {
	Listen              string
	PublicURL           string
	Protocol            string // http, https or proxy
	StateDir            string
	StateDirSet         bool
	HostBinDir          string
	IntegrationDir      string
	DisableIntegrations string
	StaleAfter          time.Duration
	ReportRate          int
	KeyTTL              time.Duration
	KeyRenewWindow      time.Duration
	SampleRetention     time.Duration
	AuditMaxBytes       int64
	TLSCert             string
	TLSKey              string
	TrustedProxies      []string
	AllowPlaintext      bool
	ResetLocalPassword  bool
	Mock                bool

	OIDCIssuer          string
	OIDCClientID        string
	OIDCClientSecret    string
	OIDCRedirectURL     string
	OIDCAllowedEmails   string
	OIDCAllowedDomains  string
	OIDCAllowUnverified bool
	AlertWebhook        string
	Pepper              string
	SessionKey          string
}

// EnvConfigPath names the .env file to load. It is the only environment
// setting that is not itself part of the file.
const EnvConfigPath = "DIY_ORCH_CONFIG"

var knownEnvKeys = map[string]bool{
	EnvConfigPath: true,

	"DIY_ORCH_LISTEN":               true,
	"DIY_ORCH_PUBLIC_URL":           true,
	"DIY_ORCH_PROTOCOL":             true,
	"DIY_ORCH_STATE_DIR":            true,
	"DIY_ORCH_HOST_BIN_DIR":         true,
	"DIY_HOST_BIN_DIR":              true,
	"DIY_ORCH_INTEGRATION_DIR":      true,
	"DIY_ORCH_DISABLE_INTEGRATIONS": true,
	"DIY_ORCH_STALE_AFTER":          true,
	"DIY_ORCH_REPORT_RATE":          true,
	"DIY_ORCH_KEY_TTL":              true,
	"DIY_ORCH_KEY_RENEW_WINDOW":     true,
	"DIY_ORCH_SAMPLE_RETENTION":     true,
	"DIY_ORCH_AUDIT_MAX_BYTES":      true,
	"DIY_ORCH_TLS_CERT":             true,
	"DIY_ORCH_TLS_KEY":              true,
	"DIY_ORCH_TRUSTED_PROXIES":      true,
	"DIY_ORCH_ALLOW_PLAINTEXT":      true,
	"DIY_ORCH_RESET_LOCAL_PASSWORD": true,
	"DIY_ORCH_MOCK":                 true,

	"DIY_ORCHESTRATOR_PUBLIC_URL":                  true,
	"DIY_ORCHESTRATOR_TRUSTED_PROXIES":             true,
	"DIY_ORCHESTRATOR_ALERT_WEBHOOK":               true,
	"DIY_ORCHESTRATOR_OIDC_ISSUER":                 true,
	"DIY_ORCHESTRATOR_OIDC_CLIENT_ID":              true,
	"DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET":          true,
	"DIY_ORCHESTRATOR_OIDC_REDIRECT_URL":           true,
	"DIY_ORCHESTRATOR_OIDC_ALLOWED_EMAILS":         true,
	"DIY_ORCHESTRATOR_OIDC_ALLOWED_DOMAINS":        true,
	"DIY_ORCHESTRATOR_OIDC_ALLOW_UNVERIFIED_EMAIL": true,
	"DIY_ORCHESTRATOR_PEPPER":                      true,
	"DIY_ORCHESTRATOR_SESSION_KEY":                 true,
}

var secretEnvKeys = map[string]bool{
	"DIY_ORCHESTRATOR_PEPPER":             true,
	"DIY_ORCHESTRATOR_SESSION_KEY":        true,
	"DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET": true,
}

func loadConfig() (config, error) {
	values, path, err := loadDotEnv()
	if err != nil {
		return config{}, err
	}
	if path != "" {
		log.Printf("diy-orchestrator: config file %s", path)
		// The file is authoritative. Clear inherited DIY_* settings that the
		// file does not name, so a stale shell or container variable cannot
		// quietly override a configured instance.
		for key := range knownEnvKeys {
			if key == EnvConfigPath {
				continue
			}
			if _, ok := values[key]; !ok {
				_ = os.Unsetenv(key)
			}
		}
		// Secrets stay in this process and are passed explicitly. Exporting
		// them would hand the pepper, session key and OIDC secret to every
		// plugin sidecar through os.Environ().
		for key, value := range values {
			if secretEnvKeys[key] {
				continue
			}
			if err := os.Setenv(key, value); err != nil {
				return config{}, fmt.Errorf("apply %s: %w", key, err)
			}
		}
	}
	get := func(keys ...string) string {
		for _, key := range keys {
			if value, ok := values[key]; ok {
				return strings.TrimSpace(value)
			}
			if value, ok := os.LookupEnv(key); ok {
				return strings.TrimSpace(value)
			}
		}
		return ""
	}

	cfg := config{
		Listen:              get("DIY_ORCH_LISTEN"),
		PublicURL:           get("DIY_ORCH_PUBLIC_URL", "DIY_ORCHESTRATOR_PUBLIC_URL"),
		Protocol:            strings.ToLower(get("DIY_ORCH_PROTOCOL")),
		StateDir:            get("DIY_ORCH_STATE_DIR"),
		HostBinDir:          get("DIY_ORCH_HOST_BIN_DIR", "DIY_HOST_BIN_DIR"),
		IntegrationDir:      get("DIY_ORCH_INTEGRATION_DIR"),
		DisableIntegrations: get("DIY_ORCH_DISABLE_INTEGRATIONS"),
		TLSCert:             get("DIY_ORCH_TLS_CERT"),
		TLSKey:              get("DIY_ORCH_TLS_KEY"),
		TrustedProxies:      splitList(get("DIY_ORCH_TRUSTED_PROXIES", "DIY_ORCHESTRATOR_TRUSTED_PROXIES")),
		AllowPlaintext:      netpolicy.EnvTrue(get("DIY_ORCH_ALLOW_PLAINTEXT")),
		ResetLocalPassword:  netpolicy.EnvTrue(get("DIY_ORCH_RESET_LOCAL_PASSWORD")),
		Mock:                netpolicy.EnvTrue(get("DIY_ORCH_MOCK")),
		OIDCIssuer:          get("DIY_ORCHESTRATOR_OIDC_ISSUER"),
		OIDCClientID:        get("DIY_ORCHESTRATOR_OIDC_CLIENT_ID"),
		OIDCClientSecret:    get("DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET"),
		OIDCRedirectURL:     get("DIY_ORCHESTRATOR_OIDC_REDIRECT_URL"),
		OIDCAllowedEmails:   get("DIY_ORCHESTRATOR_OIDC_ALLOWED_EMAILS"),
		OIDCAllowedDomains:  get("DIY_ORCHESTRATOR_OIDC_ALLOWED_DOMAINS"),
		OIDCAllowUnverified: netpolicy.EnvTrue(get("DIY_ORCHESTRATOR_OIDC_ALLOW_UNVERIFIED_EMAIL")),
		AlertWebhook:        get("DIY_ORCHESTRATOR_ALERT_WEBHOOK"),
		Pepper:              get("DIY_ORCHESTRATOR_PEPPER"),
		SessionKey:          get("DIY_ORCHESTRATOR_SESSION_KEY"),
	}
	_, cfg.StateDirSet = os.LookupEnv("DIY_ORCH_STATE_DIR")
	if cfg.StateDir == "" {
		cfg.StateDir = defaultStateDir()
	}
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:8095"
	}
	if cfg.Protocol == "" {
		cfg.Protocol = "http"
	}

	var parseErr error
	cfg.StaleAfter, parseErr = durationValue("DIY_ORCH_STALE_AFTER", 5*time.Minute)
	if parseErr != nil {
		return config{}, parseErr
	}
	cfg.KeyTTL, parseErr = durationValue("DIY_ORCH_KEY_TTL", 90*24*time.Hour)
	if parseErr != nil {
		return config{}, parseErr
	}
	cfg.KeyRenewWindow, parseErr = durationValue("DIY_ORCH_KEY_RENEW_WINDOW", 30*24*time.Hour)
	if parseErr != nil {
		return config{}, parseErr
	}
	cfg.SampleRetention, parseErr = durationValue("DIY_ORCH_SAMPLE_RETENTION", 7*24*time.Hour)
	if parseErr != nil {
		return config{}, parseErr
	}
	if cfg.ReportRate, parseErr = intValue("DIY_ORCH_REPORT_RATE", 60); parseErr != nil {
		return config{}, parseErr
	}
	if cfg.AuditMaxBytes, parseErr = int64Value("DIY_ORCH_AUDIT_MAX_BYTES", 16<<20); parseErr != nil {
		return config{}, parseErr
	}
	if err := cfg.validate(); err != nil {
		return config{}, err
	}
	return cfg, nil
}

func (c config) validate() error {
	if c.Listen == "" {
		return errors.New("DIY_ORCH_LISTEN is required")
	}
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("DIY_ORCH_LISTEN %q: %w", c.Listen, err)
	}
	if c.PublicURL == "" {
		return errors.New("DIY_ORCH_PUBLIC_URL is required")
	}
	u, err := url.Parse(c.PublicURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("DIY_ORCH_PUBLIC_URL %q must be an absolute http(s) URL", c.PublicURL)
	}
	if c.ReportRate <= 0 {
		return errors.New("DIY_ORCH_REPORT_RATE must be positive")
	}
	if c.AuditMaxBytes <= 0 {
		return errors.New("DIY_ORCH_AUDIT_MAX_BYTES must be positive")
	}
	if c.StaleAfter <= 0 || c.KeyTTL <= 0 || c.KeyRenewWindow <= 0 || c.SampleRetention <= 0 {
		return errors.New("durations must be positive")
	}
	if c.KeyRenewWindow >= c.KeyTTL {
		return errors.New("DIY_ORCH_KEY_RENEW_WINDOW must be shorter than DIY_ORCH_KEY_TTL")
	}
	for _, cidr := range c.TrustedProxies {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			return fmt.Errorf("DIY_ORCH_TRUSTED_PROXIES %q: %w", cidr, err)
		}
	}
	if c.Protocol != "proxy" && isLoopbackListen(c.Listen) && !isLoopbackHost(u.Hostname()) {
		return errors.New("DIY_ORCH_LISTEN is loopback but DIY_ORCH_PUBLIC_URL is not; devices cannot reach it without a proxy, so use protocol=proxy or bind a reachable address")
	}

	switch c.Protocol {
	case "http":
		if u.Scheme != "http" {
			return fmt.Errorf("DIY_ORCH_PROTOCOL=http requires an http:// DIY_ORCH_PUBLIC_URL, got %s", u.Scheme)
		}
		if c.TLSCert != "" || c.TLSKey != "" {
			return errors.New("DIY_ORCH_PROTOCOL=http does not use DIY_ORCH_TLS_CERT or DIY_ORCH_TLS_KEY")
		}
		if !c.AllowPlaintext && !netpolicy.PlaintextHostAllowed(u.Hostname()) {
			return errors.New("an http:// DIY_ORCH_PUBLIC_URL on a public address or hostname requires DIY_ORCH_ALLOW_PLAINTEXT=1")
		}
	case "https":
		if u.Scheme != "https" {
			return fmt.Errorf("DIY_ORCH_PROTOCOL=https requires an https:// DIY_ORCH_PUBLIC_URL, got %s", u.Scheme)
		}
		if c.TLSCert == "" || c.TLSKey == "" {
			return errors.New("DIY_ORCH_PROTOCOL=https requires DIY_ORCH_TLS_CERT and DIY_ORCH_TLS_KEY")
		}
		if err := readableFile("DIY_ORCH_TLS_CERT", c.TLSCert); err != nil {
			return err
		}
		if err := readableFile("DIY_ORCH_TLS_KEY", c.TLSKey); err != nil {
			return err
		}
		if c.AllowPlaintext {
			return errors.New("DIY_ORCH_ALLOW_PLAINTEXT is only valid with DIY_ORCH_PROTOCOL=http")
		}
	case "proxy":
		if u.Scheme != "https" {
			return fmt.Errorf("DIY_ORCH_PROTOCOL=proxy requires an https:// DIY_ORCH_PUBLIC_URL, got %s", u.Scheme)
		}
		if c.TLSCert != "" || c.TLSKey != "" {
			return errors.New("DIY_ORCH_PROTOCOL=proxy terminates TLS at the proxy; leave DIY_ORCH_TLS_CERT and DIY_ORCH_TLS_KEY empty")
		}
		if c.AllowPlaintext {
			return errors.New("DIY_ORCH_ALLOW_PLAINTEXT is only valid with DIY_ORCH_PROTOCOL=http")
		}
		if len(c.TrustedProxies) == 0 {
			return errors.New("DIY_ORCH_PROTOCOL=proxy requires DIY_ORCH_TRUSTED_PROXIES")
		}
	default:
		return fmt.Errorf("DIY_ORCH_PROTOCOL %q must be http, https or proxy", c.Protocol)
	}
	return nil
}

func durationValue(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s %q: %w", key, raw, err)
	}
	return value, nil
}

func intValue(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s %q: %w", key, raw, err)
	}
	return value, nil
}

func int64Value(key string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s %q: %w", key, raw, err)
	}
	return value, nil
}

// loadDotEnv reads DIY_ORCH_CONFIG, then ./.env, then the installed path. An
// explicit path must exist; a default candidate that is absent is skipped.
func loadDotEnv() (map[string]string, string, error) {
	path := strings.TrimSpace(os.Getenv(EnvConfigPath))
	explicit := path != ""
	if path == "" {
		for _, candidate := range []string{".env", "/etc/diy-orchestrator/env"} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				path = candidate
				break
			}
		}
	}
	if path == "" {
		return nil, "", nil
	}
	info, err := os.Stat(path)
	if err != nil {
		if explicit {
			return nil, "", fmt.Errorf("read %s: %w", path, err)
		}
		return nil, "", nil
	}
	if info.IsDir() {
		return nil, "", fmt.Errorf("%s is a directory", path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		log.Printf("warning: %s is readable by group or others; use mode 0600", path)
	}
	values, err := parseDotEnv(path)
	if err != nil {
		return nil, "", err
	}
	return values, path, nil
}

func parseDotEnv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	values := make(map[string]string)
	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, raw, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: expected KEY=VALUE", path, lineNo)
		}
		key = strings.TrimSpace(key)
		if !validEnvKey(key) {
			return nil, fmt.Errorf("%s:%d: invalid key %q", path, lineNo, key)
		}
		if strings.HasPrefix(key, "DIY_") && !knownEnvKeys[key] {
			return nil, fmt.Errorf("%s:%d: unknown key %q", path, lineNo, key)
		}
		if _, duplicate := values[key]; duplicate {
			return nil, fmt.Errorf("%s:%d: duplicate key %q", path, lineNo, key)
		}
		value, err := dotEnvValue(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
		values[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func dotEnvValue(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if raw[0] == '"' {
		if len(raw) < 2 || raw[len(raw)-1] != '"' {
			return "", errors.New("unterminated double-quoted value")
		}
		value, err := strconv.Unquote(raw)
		if err != nil {
			return "", err
		}
		return value, nil
	}
	if raw[0] == '\'' {
		if len(raw) < 2 || raw[len(raw)-1] != '\'' {
			return "", errors.New("unterminated single-quoted value")
		}
		return raw[1 : len(raw)-1], nil
	}
	return raw, nil
}

func validEnvKey(key string) bool {
	if key == "" || (key[0] >= '0' && key[0] <= '9') {
		return false
	}
	for _, r := range key {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			continue
		}
		return false
	}
	return true
}

func isLoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	return isLoopbackHost(host)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func readableFile(key, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%s %q: %w", key, path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s %q is a directory", key, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%s %q: %w", key, path, err)
	}
	return f.Close()
}
