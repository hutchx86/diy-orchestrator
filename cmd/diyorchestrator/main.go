// Command diyorchestrator issues report keys, accepts monitoring reports over
// the push API, and serves the Fleet view.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/integrations/spec"
	alertstore "github.com/hutchx86/diy-orchestrator/internal/alerts"
	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/authn"
	"github.com/hutchx86/diy-orchestrator/internal/buildinfo"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/demo"
	"github.com/hutchx86/diy-orchestrator/internal/integrationprefs"
	"github.com/hutchx86/diy-orchestrator/internal/netpolicy"
	"github.com/hutchx86/diy-orchestrator/internal/notify"
	"github.com/hutchx86/diy-orchestrator/internal/oidcauth"
	"github.com/hutchx86/diy-orchestrator/internal/store"
	"github.com/hutchx86/diy-orchestrator/internal/web"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var (
		stateDirFlag        = flag.String("state-dir", "", "state directory (default: $XDG_STATE_HOME/diy-orchestrator)")
		hostBinDir          = flag.String("host-bin-dir", "", "directory of diy-host release assets (or DIY_HOST_BIN_DIR)")
		listen              = flag.String("listen", "127.0.0.1:8095", "HTTP listen address")
		publicURL           = flag.String("public-url", "", "external base URL used in issued endpoints")
		staleAfter          = flag.Duration("stale-after", 5*time.Minute, "age after which a report is stale")
		reportRate          = flag.Int("report-rate", 60, "reports per minute per key")
		keyTTL              = flag.Duration("key-ttl", 90*24*time.Hour, "default API key lifetime")
		keyRenewWindow      = flag.Duration("key-renew-window", 30*24*time.Hour, "renew a key's expiry when it is within this window before expiry")
		sampleRetention     = flag.Duration("sample-retention", 7*24*time.Hour, "how long raw metric samples stay in SQLite")
		auditMaxBytes       = flag.Int64("audit-max-bytes", 16<<20, "rotate audit.jsonl at this size (one previous file is kept)")
		tlsCert             = flag.String("tls-cert", "", "TLS certificate path")
		tlsKey              = flag.String("tls-key", "", "TLS key path")
		behindTLSProxy      = flag.Bool("behind-tls-proxy", false, "TLS is terminated by a trusted reverse proxy")
		trustedProxies      = flag.String("trusted-proxy", "", "comma-separated CIDRs allowed to supply X-Forwarded-For / X-Real-IP")
		allowPlaintext      = flag.Bool("allow-plaintext", false, "allow plaintext HTTP on a non-loopback listen address or -public-url (trusted lab networks only)")
		devNoAuth           = flag.Bool("dev-insecure-no-auth", false, "deprecated and ignored: the local administrator login is always required")
		resetLocal          = flag.Bool("reset-local-password", false, "clear the local admin password and show first-run setup")
		mockMode            = flag.Bool("mock", false, "seed synthetic projects in a temporary state directory")
		oidcIssuer          = flag.String("oidc-issuer", "", "Authentik issuer URL")
		oidcClientID        = flag.String("oidc-client-id", "", "Authentik client ID")
		oidcSecret          = flag.String("oidc-client-secret", "", "Authentik client secret (or DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET)")
		oidcRedirect        = flag.String("oidc-redirect-url", "", "OIDC callback URL")
		oidcEmails          = flag.String("oidc-allowed-emails", "", "comma-separated OIDC email allowlist")
		oidcDomains         = flag.String("oidc-allowed-domains", "", "comma-separated OIDC email domain allowlist")
		oidcUnverified      = flag.Bool("oidc-allow-unverified-email", false, "accept allowlisted emails the provider does not mark email_verified (or DIY_ORCHESTRATOR_OIDC_ALLOW_UNVERIFIED_EMAIL=1)")
		alertWebhook        = flag.String("alert-webhook", "", "URL for alert lifecycle webhook events")
		disableIntegrations = flag.String("disable-integrations", "", `comma-separated integration kinds to disable on first run, or "all"; later runs use <state>/integrations.json`)
		integrationDir      = flag.String("integration-dir", "", "directory of drop-in integration manifests (or DIY_ORCH_INTEGRATION_DIR)")
	)
	flag.Parse()

	if *publicURL == "" {
		*publicURL = os.Getenv("DIY_ORCHESTRATOR_PUBLIC_URL")
	}
	if *trustedProxies == "" {
		*trustedProxies = os.Getenv("DIY_ORCHESTRATOR_TRUSTED_PROXIES")
	}
	if *hostBinDir == "" {
		*hostBinDir = os.Getenv("DIY_HOST_BIN_DIR")
	}
	if *oidcIssuer == "" {
		*oidcIssuer = os.Getenv("DIY_ORCHESTRATOR_OIDC_ISSUER")
	}
	if *oidcClientID == "" {
		*oidcClientID = os.Getenv("DIY_ORCHESTRATOR_OIDC_CLIENT_ID")
	}
	if *oidcRedirect == "" {
		*oidcRedirect = os.Getenv("DIY_ORCHESTRATOR_OIDC_REDIRECT_URL")
	}
	if *oidcSecret == "" {
		*oidcSecret = os.Getenv("DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET")
	}
	if *oidcEmails == "" {
		*oidcEmails = os.Getenv("DIY_ORCHESTRATOR_OIDC_ALLOWED_EMAILS")
	}
	if *oidcDomains == "" {
		*oidcDomains = os.Getenv("DIY_ORCHESTRATOR_OIDC_ALLOWED_DOMAINS")
	}
	if !*oidcUnverified && envBool("DIY_ORCHESTRATOR_OIDC_ALLOW_UNVERIFIED_EMAIL") {
		*oidcUnverified = true
	}
	if *alertWebhook == "" {
		*alertWebhook = os.Getenv("DIY_ORCHESTRATOR_ALERT_WEBHOOK")
	}
	if *disableIntegrations == "" {
		*disableIntegrations = os.Getenv("DIY_ORCH_DISABLE_INTEGRATIONS")
	}
	if *integrationDir == "" {
		*integrationDir = os.Getenv("DIY_ORCH_INTEGRATION_DIR")
	}
	if !*resetLocal && envBool("DIY_ORCHESTRATOR_RESET_LOCAL_PASSWORD") {
		*resetLocal = true
	}

	stateDir := *stateDirFlag
	if stateDir == "" {
		stateDir = defaultStateDir()
	}
	if *mockMode {
		*devNoAuth = true
		if *stateDirFlag == "" {
			dir, err := os.MkdirTemp("", "diy-orchestrator-mock-*")
			if err != nil {
				return fmt.Errorf("mock state dir: %w", err)
			}
			stateDir = dir
		}
	}

	if err := validatePosture(*listen, *tlsCert, *tlsKey,
		*behindTLSProxy, *allowPlaintext, *publicURL); err != nil {
		return err
	}

	pepper, err := loadPepper(stateDir)
	if err != nil {
		return err
	}
	st, err := store.Open(stateDir, pepper, store.Options{
		KeyTTL:          *keyTTL,
		KeyRenewWindow:  *keyRenewWindow,
		SampleRetention: *sampleRetention,
		AuditMaxBytes:   *auditMaxBytes,
	})
	if err != nil {
		return err
	}
	defer st.Close()
	alertsStore, err := alertstore.Open(filepath.Join(stateDir, "alerts.json"))
	if err != nil {
		return err
	}
	alertsStore.SetLogger(st.Audit)
	if *alertWebhook != "" {
		hook, err := notify.NewWebhook(*alertWebhook, nil, log.Default())
		if err != nil {
			return err
		}
		defer hook.Close()
		alertsStore.SetNotifier(hook.Notify)
	}

	if *mockMode {
		if err := demo.Seed(st); err != nil {
			return err
		}
		log.Printf("diy-orchestrator: mock mode, seeded state in %s", stateDir)
	}

	cookieSecure := *tlsCert != "" || *behindTLSProxy
	sessionKey, err := loadOrCreateSecret(filepath.Join(stateDir, "session.key"), "DIY_ORCHESTRATOR_SESSION_KEY")
	if err != nil {
		return err
	}
	auth, err := authn.New(filepath.Join(stateDir, "auth.json"), sessionKey, cookieSecure)
	if err != nil {
		return err
	}
	auth.SetLogger(st.Audit)
	if *resetLocal {
		if err := auth.ClearLocalPassword(); err != nil {
			return fmt.Errorf("reset local password: %w", err)
		}
		st.Audit("local_password_reset", map[string]any{"actor": "startup"})
		log.Printf("diy-orchestrator: local admin password cleared")
	}
	if auth.NeedsSetup() {
		log.Printf("diy-orchestrator: no local administrator yet; complete setup at /auth/setup with setup code %s", auth.SetupCode())
	}

	// Explicit flags/environment win over the auth file, so automated
	// provisioning stays authoritative. Otherwise use the saved settings.
	fileOIDC := auth.OIDCConfig()
	if *oidcIssuer == "" && *oidcClientID == "" && *oidcRedirect == "" && *oidcSecret == "" && fileOIDC != nil {
		*oidcIssuer = fileOIDC.IssuerURL
		*oidcClientID = fileOIDC.ClientID
		*oidcRedirect = fileOIDC.RedirectURL
		*oidcSecret = fileOIDC.ClientSecret
	} else if *oidcIssuer != "" || *oidcClientID != "" || *oidcRedirect != "" || *oidcSecret != "" {
		auth.SetOIDCManaged(true)
	}

	var provider *oidcauth.Authenticator
	if *oidcIssuer != "" {
		if *oidcSecret == "" {
			return errors.New("OIDC client secret is missing; set -oidc-client-secret or DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET")
		}
		if *oidcClientID == "" || *oidcRedirect == "" {
			return errors.New("OIDC requires -oidc-client-id and -oidc-redirect-url")
		}
		provider, err = oidcauth.New(context.Background(), oidcauth.Config{
			IssuerURL:      *oidcIssuer,
			ClientID:       *oidcClientID,
			ClientSecret:   *oidcSecret,
			RedirectURL:    *oidcRedirect,
			SessionKey:     sessionKey,
			CookieSecure:   cookieSecure,
			AllowedEmails:  splitList(*oidcEmails),
			AllowedDomains: splitList(*oidcDomains),
			// The local manager mints OIDC sessions too, so logout,
			// password reset and local-login changes revoke them.
			Sessions:             auth,
			AllowUnverifiedEmail: *oidcUnverified,
		})
		if err != nil {
			return err
		}
	}

	items := []integrations.Integration{}
	if *integrationDir != "" {
		discovered, errs := spec.LoadDir(*integrationDir)
		for _, err := range errs {
			log.Printf("diy-orchestrator: integration manifest rejected: %v", err)
		}
		if len(discovered) > 0 {
			log.Printf("diy-orchestrator: loaded %d integration manifest(s) from %s", len(discovered), *integrationDir)
		}
		items = append(items, discovered...)
	}
	if len(items) == 0 {
		log.Printf("diy-orchestrator: no integrations loaded; set -integration-dir or DIY_ORCH_INTEGRATION_DIR")
	}
	integrationRegistry, err := integrations.New(items...)
	if err != nil {
		return fmt.Errorf("integrations: %w", err)
	}
	for _, item := range items {
		meta := item.Metadata()
		reason := integrations.DependencyProblem(item, buildinfo.Version)
		if reason == "" {
			continue
		}
		if err := integrationRegistry.SetBlocked(meta.Kind, reason); err != nil {
			return err
		}
		// A blocked integration stays off until the process restarts with the
		// dependency in place.
		if err := integrationRegistry.SetEnabled(meta.Kind, false); err != nil {
			return err
		}
		log.Printf("diy-orchestrator: integration %s is blocked: %s", meta.Kind, reason)
	}
	prefsPath := filepath.Join(stateDir, "integrations.json")
	disabled, havePrefs, err := integrationprefs.Load(prefsPath)
	if err != nil {
		return err
	}
	if havePrefs {
		if strings.TrimSpace(*disableIntegrations) != "" {
			log.Printf("diy-orchestrator: -disable-integrations ignored; %s controls integration state", prefsPath)
		}
		for _, kind := range disabled {
			if !integrationRegistry.Registered(kind) {
				log.Printf("diy-orchestrator: %s names unknown integration %q; keeping the setting", prefsPath, kind)
				continue
			}
			if err := integrationRegistry.SetEnabled(kind, false); err != nil {
				return err
			}
		}
	} else {
		disabled, err = applyDisabledIntegrations(integrationRegistry, *disableIntegrations)
		if err != nil {
			return err
		}
		if err := integrationprefs.Save(prefsPath, disabled); err != nil {
			return err
		}
	}
	if len(disabled) > 0 {
		log.Printf("diy-orchestrator: disabled integrations: %s", strings.Join(disabled, ", "))
	}

	srv, err := web.New(web.Config{
		Store:                st,
		AuditPath:            filepath.Join(stateDir, "audit.jsonl"),
		HostBinDir:           *hostBinDir,
		Control:              control.New(st.Audit),
		Integrations:         integrationRegistry,
		IntegrationDir:       *integrationDir,
		IntegrationPrefsPath: prefsPath,
		PublicURL:            *publicURL,
		StaleAfter:           *staleAfter,
		ReportsPerMinute:     *reportRate,
		Auth:                 auth,
		Alerts:               alertsStore,
		OIDC:                 provider,
		DevNoAuth:            *devNoAuth,
		CookieSecure:         cookieSecure,
		BehindTLSProxy:       *behindTLSProxy,
		TrustedProxies:       splitList(*trustedProxies),
		AllowPlaintext:       *allowPlaintext,
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	// Start process-backed integrations only now that the enabled set is final.
	for _, status := range integrationRegistry.Status() {
		kind := status.Metadata.Kind
		if !status.Enabled {
			continue
		}
		managed, ok := integrationRegistry.Managed(kind)
		if !ok {
			continue
		}
		if err := managed.Start(); err != nil {
			log.Printf("diy-orchestrator: integration %s plugin failed: %v", kind, err)
			_ = integrationRegistry.SetBlocked(kind,
				"plugin failed to start: "+err.Error()+"; fix it and restart.")
			_ = integrationRegistry.SetEnabled(kind, false)
		}
	}

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdown)
	}()

	authMode := "local"
	if provider != nil {
		authMode = "local+oidc"
	}
	if auth.NeedsSetup() {
		authMode = "setup-required"
	}
	log.Printf("diy-orchestrator: state=%s listen=%s auth=%s rate=%d/min", stateDir, *listen, authMode, *reportRate)
	if *devNoAuth {
		// A relay can forward any loopback listener to the network, so the
		// admin login stays on; the flag is kept only so old scripts start.
		log.Printf("warning: -dev-insecure-no-auth is ignored; the local administrator login is always required")
	}
	if *allowPlaintext {
		log.Printf("warning: plaintext HTTP is explicitly allowed (listen %s, public URL %s)", *listen, *publicURL)
	}
	for _, cidr := range splitList(*trustedProxies) {
		if _, network, err := net.ParseCIDR(cidr); err == nil && network.Contains(net.IPv4(127, 0, 0, 1)) {
			log.Printf("warning: -trusted-proxy %s includes loopback; a TCP relay such as diyorchestrator-relay "+
				"must not forward to this listener, or relayed clients can forge X-Forwarded-For", cidr)
		}
	}

	if *tlsCert != "" {
		if err := httpSrv.ListenAndServeTLS(*tlsCert, *tlsKey); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func validatePosture(listen, tlsCert, tlsKey string,
	behindTLSProxy, allowPlaintext bool, publicURL string) error {
	if (tlsCert == "") != (tlsKey == "") {
		return errors.New("both -tls-cert and -tls-key are required, or neither")
	}
	loopback := isLoopback(listen)
	if !loopback {
		if tlsCert == "" && !behindTLSProxy && !allowPlaintext {
			return errors.New("non-loopback listen requires TLS, -behind-tls-proxy, or explicit -allow-plaintext")
		}
		if publicURL == "" {
			return errors.New("non-loopback listen requires -public-url so issued endpoints are correct")
		}
	}
	// Agents and installers fetch code and keys from the public URL. Plain
	// HTTP there is only acceptable on a trusted network, and must be asked
	// for, even when the process itself listens on loopback behind a relay.
	if publicURL != "" {
		u, err := url.Parse(publicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("-public-url %q must be an absolute http(s) URL", publicURL)
		}
		if u.Scheme == "http" && !netpolicy.PlaintextHostAllowed(u.Hostname()) && !allowPlaintext {
			return errors.New("an http:// -public-url on a public or hostname host requires explicit -allow-plaintext")
		}
	}
	return nil
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func envBool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func splitList(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// applyDisabledIntegrations hides the named kinds, or every kind when the spec
// is "all". It returns the kinds it disabled so startup can log them.
func applyDisabledIntegrations(registry *integrations.Registry, spec string) ([]string, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	kinds := splitList(spec)
	if strings.EqualFold(spec, "all") {
		kinds = registry.Kinds()
	}
	for _, kind := range kinds {
		if err := registry.SetEnabled(kind, false); err != nil {
			return nil, err
		}
	}
	return kinds, nil
}

// loadPepper refuses to generate a replacement pepper when the state already
// contains projects. A new pepper would silently invalidate every issued key;
// the operator must restore the original or reset the keys deliberately.
func loadPepper(stateDir string) ([]byte, error) {
	path := filepath.Join(stateDir, "pepper")
	if strings.TrimSpace(os.Getenv(apikey.PepperEnv)) != "" {
		return apikey.LoadOrCreatePepper(path)
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(filepath.Join(stateDir, "projects.json")); err == nil {
			return nil, fmt.Errorf("state %s has projects but no pepper; restore the pepper file or reset all keys deliberately", stateDir)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("inspect state %s: %w", stateDir, err)
		}
	}
	return apikey.LoadOrCreatePepper(path)
}

func defaultStateDir() string {
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		return filepath.Join(v, "diy-orchestrator")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".diy-orchestrator"
	}
	return filepath.Join(home, ".local", "state", "diy-orchestrator")
}

func loadOrCreateSecret(path, envName string) ([]byte, error) {
	if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
		return decodeSecret(v, envName)
	}
	if raw, err := os.ReadFile(path); err == nil {
		return decodeSecret(strings.TrimSpace(string(raw)), path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return decodeSecret(strings.TrimSpace(string(raw)), path)
	}
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString(hex.EncodeToString(b) + "\n"); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return b, nil
}

func decodeSecret(v, name string) ([]byte, error) {
	if b, err := hex.DecodeString(v); err == nil && len(b) >= 32 {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(v); err == nil && len(b) >= 32 {
		return b, nil
	}
	return nil, fmt.Errorf("%s must be at least 32 bytes, hex or base64 encoded", name)
}
