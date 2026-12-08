package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
)

func TestLoadPepperRefusesToReplaceExistingState(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{"schema":"x","projects":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadPepper(dir, ""); err == nil || !strings.Contains(err.Error(), "no pepper") {
		t.Fatalf("loadPepper = %v, want missing pepper error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pepper")); !os.IsNotExist(err) {
		t.Fatalf("pepper was created despite existing projects: %v", err)
	}
}

func TestLoadPepperCreatesOnEmptyState(t *testing.T) {
	dir := t.TempDir()
	pepper, err := loadPepper(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(pepper) < 32 {
		t.Fatalf("pepper length = %d", len(pepper))
	}
	info, err := os.Stat(filepath.Join(dir, "pepper"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("pepper mode = %o", info.Mode().Perm())
	}
}

func TestLoadPepperUsesExplicitOverride(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("ab", 32)
	pepper, err := loadPepper(dir, want)
	if err != nil {
		t.Fatal(err)
	}
	if len(pepper) != 32 {
		t.Fatalf("pepper length = %d", len(pepper))
	}
}

func TestConfigPlaintextPublicURL(t *testing.T) {
	for _, tc := range []struct {
		name, listen, public, protocol string
		allow, cert, wantErr           bool
	}{
		{"http private url", "0.0.0.0:8099", "http://10.0.0.5:8099", "http", false, false, false}, // leak-allow: test address
		{"http CGNAT url", "0.0.0.0:8099", "http://100.64.0.1:8099", "http", false, false, false}, // leak-allow: test address
		{"http public url", "0.0.0.0:8099", "http://8.8.8.8:8099", "http", false, false, true},
		{"http public url, opted in", "0.0.0.0:8099", "http://8.8.8.8:8099", "http", true, false, false},
		{"http link-local url", "0.0.0.0:8099", "http://169.254.1.1:8099", "http", false, false, true}, // leak-allow: test address
		{"https public url", "0.0.0.0:8099", "https://orch.example", "https", false, true, false},
		{"https missing cert", "0.0.0.0:8099", "https://orch.example", "https", false, false, true},
		{"http loopback url", "127.0.0.1:8097", "http://127.0.0.1:8097", "http", false, false, false},
		{"loopback listen, public url", "127.0.0.1:8097", "http://10.0.0.5:8099", "http", false, false, true}, // leak-allow: test address
		{"empty public url", "127.0.0.1:8097", "", "http", false, false, true},
		{"not a url", "0.0.0.0:8099", "orch.example", "http", false, false, true},
		{"scheme mismatch", "0.0.0.0:8099", "https://orch.example", "http", false, false, true},
		{"unknown protocol", "0.0.0.0:8099", "https://orch.example", "ftp", false, false, true},
	} {
		cfg := config{Listen: tc.listen, PublicURL: tc.public, Protocol: tc.protocol, AllowPlaintext: tc.allow,
			StaleAfter: time.Minute, ReportRate: 60, KeyTTL: time.Hour, KeyRenewWindow: time.Minute,
			SampleRetention: time.Hour, AuditMaxBytes: 1}
		if tc.cert {
			dir := t.TempDir()
			cfg.TLSCert = filepath.Join(dir, "cert.pem")
			cfg.TLSKey = filepath.Join(dir, "key.pem")
			for _, path := range []string{cfg.TLSCert, cfg.TLSKey} {
				if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		err := cfg.validate()
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
	}
}

func TestConfigProxyRequiresTrustedProxies(t *testing.T) {
	base := config{Listen: "127.0.0.1:8095", PublicURL: "https://orch.example", Protocol: "proxy",
		StaleAfter: time.Minute, ReportRate: 60, KeyTTL: time.Hour, KeyRenewWindow: time.Minute,
		SampleRetention: time.Hour, AuditMaxBytes: 1}
	if err := base.validate(); err == nil {
		t.Fatal("proxy without trusted proxies was accepted")
	}
	base.TrustedProxies = []string{"127.0.0.1/32"}
	if err := base.validate(); err != nil {
		t.Fatalf("proxy with trusted proxies: %v", err)
	}
	base.Listen = "0.0.0.0:8095"
	if err := base.validate(); err == nil {
		t.Fatal("proxy mode accepted a non-loopback listener")
	}
	base.Listen = "127.0.0.1:8095"
	base.TLSCert, base.TLSKey = "cert.pem", "key.pem"
	if err := base.validate(); err == nil {
		t.Fatal("proxy with local TLS was accepted")
	}
}

func TestConfigRejectsWorldReadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("DIY_ORCH_LISTEN=127.0.0.1:8095\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIY_ORCH_CONFIG", path)
	if _, _, err := loadDotEnv(); err == nil {
		t.Fatal("world-readable config was accepted")
	}
}

func TestApplyDisabledIntegrations(t *testing.T) {
	reg, err := builtin.New()
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := applyDisabledIntegrations(reg, "diy-port, diy-key")
	if err != nil {
		t.Fatal(err)
	}
	if len(disabled) != 2 || reg.Enabled("diy-port") || reg.Enabled("diy-key") {
		t.Fatalf("disabled = %v, port=%v key=%v", disabled, reg.Enabled("diy-port"), reg.Enabled("diy-key"))
	}
	if !reg.Enabled("diy-sdwan") {
		t.Fatal("diy-sdwan was disabled unexpectedly")
	}

	all, err := builtin.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyDisabledIntegrations(all, "all"); err != nil {
		t.Fatal(err)
	}
	if len(all.Types()) != 0 {
		t.Fatalf("all types = %v", all.Types())
	}
	if all.ReferencesNode("deployments") {
		t.Fatal("disabled integrations still reference deployments")
	}
	if all.ReferencesNode("hosts") {
		t.Fatal("disabled host manager still references hosts")
	}
	if _, err := applyDisabledIntegrations(all, "missing"); err == nil {
		t.Fatal("unknown integration was accepted")
	}
}

func TestConfigPlaintextListen(t *testing.T) {
	// A non-loopback plaintext listener starts without opt-in; the guard
	// limits its clients. A public URL is still required.
	base := config{Listen: "0.0.0.0:8099", PublicURL: "http://10.0.0.5:8099", Protocol: "http", // leak-allow: test address
		StaleAfter: time.Minute, ReportRate: 60, KeyTTL: time.Hour, KeyRenewWindow: time.Minute,
		SampleRetention: time.Hour, AuditMaxBytes: 1} // leak-allow: test address
	if err := base.validate(); err != nil {
		t.Fatalf("private plaintext listen: %v", err)
	}
	base.PublicURL = ""
	if err := base.validate(); err == nil {
		t.Fatal("non-loopback listen without a public URL accepted")
	}
}

func TestParseDotEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	body := "# comment\n" +
		"DIY_ORCH_LISTEN=0.0.0.0:8099\n" +
		"export DIY_ORCH_PUBLIC_URL=\"http://10.10.100.210:8099\"\n" + // leak-allow: test address
		"DIY_ORCH_PROTOCOL='http'\n" +
		"DIY_ORCH_TRUSTED_PROXIES=127.0.0.1/32,::1/128\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	values, err := parseDotEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"DIY_ORCH_LISTEN":          "0.0.0.0:8099",
		"DIY_ORCH_PUBLIC_URL":      "http://10.10.100.210:8099", // leak-allow: test address
		"DIY_ORCH_PROTOCOL":        "http",
		"DIY_ORCH_TRUSTED_PROXIES": "127.0.0.1/32,::1/128",
	}
	for key, value := range want {
		if values[key] != value {
			t.Errorf("%s = %q, want %q", key, values[key], value)
		}
	}
}

func TestParseDotEnvRejectsUnknownKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("DIY_ORCH_TYPO=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := parseDotEnv(path); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("parseDotEnv = %v, want unknown key error", err)
	}
}

func TestParseDotEnvRejectsDuplicateKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("DIY_ORCH_LISTEN=a\nDIY_ORCH_LISTEN=b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := parseDotEnv(path); err == nil || !strings.Contains(err.Error(), "duplicate key") {
		t.Fatalf("parseDotEnv = %v, want duplicate key error", err)
	}
}

func TestLoadConfigFileWinsOverEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	body := "DIY_ORCH_LISTEN=0.0.0.0:8099\n" +
		"DIY_ORCH_PUBLIC_URL=http://10.10.100.210:8099\n" + // leak-allow: test address
		"DIY_ORCH_PROTOCOL=http\n" +
		"DIY_ORCH_STATE_DIR=/tmp/diy-orchestrator-test\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"DIY_ORCH_LISTEN", "DIY_ORCH_PUBLIC_URL", "DIY_ORCH_PROTOCOL", "DIY_ORCH_STATE_DIR",
		"DIY_ORCH_STALE_AFTER", "DIY_ORCH_REPORT_RATE", "DIY_ORCH_KEY_TTL", "DIY_ORCH_KEY_RENEW_WINDOW",
		"DIY_ORCH_SAMPLE_RETENTION", "DIY_ORCH_AUDIT_MAX_BYTES", "DIY_ORCH_TLS_CERT", "DIY_ORCH_TLS_KEY",
		"DIY_ORCH_TRUSTED_PROXIES", "DIY_ORCH_ALLOW_PLAINTEXT",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("DIY_ORCH_LISTEN", "127.0.0.1:1")
	t.Setenv("DIY_ORCH_ALLOW_PLAINTEXT", "1")
	t.Setenv("DIY_ORCH_CONFIG", path)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AllowPlaintext {
		t.Fatal("inherited DIY_ORCH_ALLOW_PLAINTEXT was not cleared by the config file")
	}
	if cfg.Listen != "0.0.0.0:8099" {
		t.Fatalf("listen = %q, want the file value", cfg.Listen)
	}
	if cfg.PublicURL != "http://10.10.100.210:8099" { // leak-allow: test address
		t.Fatalf("public URL = %q", cfg.PublicURL)
	}
}

func TestLoadConfigKeepsSecretsOutOfEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	body := "DIY_ORCH_LISTEN=127.0.0.1:8095\n" +
		"DIY_ORCH_PUBLIC_URL=http://127.0.0.1:8095\n" +
		"DIY_ORCH_PROTOCOL=http\n" +
		"DIY_ORCH_STATE_DIR=/tmp/diy-orchestrator-secret-test\n" +
		"DIY_ORCHESTRATOR_PEPPER=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"DIY_ORCHESTRATOR_SESSION_KEY=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\n" +
		"DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET=oidc-secret\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"DIY_ORCH_LISTEN", "DIY_ORCH_PUBLIC_URL", "DIY_ORCH_PROTOCOL", "DIY_ORCH_STATE_DIR",
		"DIY_ORCHESTRATOR_PEPPER", "DIY_ORCHESTRATOR_SESSION_KEY", "DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("DIY_ORCH_CONFIG", path)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Pepper == "" || cfg.SessionKey == "" || cfg.OIDCClientSecret != "oidc-secret" {
		t.Fatalf("secrets were not loaded into the config: %+v", cfg)
	}
	for _, key := range []string{"DIY_ORCHESTRATOR_PEPPER", "DIY_ORCHESTRATOR_SESSION_KEY", "DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET"} {
		if got := os.Getenv(key); got != "" {
			t.Errorf("%s leaked into the process environment as %q", key, got)
		}
	}
}

func TestConfigRejectsLongRenewWindow(t *testing.T) {
	cfg := config{Listen: "0.0.0.0:8099", PublicURL: "http://10.0.0.5:8099", Protocol: "http", // leak-allow: test address
		StaleAfter: time.Minute, ReportRate: 60, KeyTTL: time.Hour, KeyRenewWindow: time.Hour,
		SampleRetention: time.Hour, AuditMaxBytes: 1} // leak-allow: test address
	if err := cfg.validate(); err == nil {
		t.Fatal("renew window equal to TTL was accepted")
	}
}

func TestConfigRejectsInvalidTrustedProxy(t *testing.T) {
	cfg := config{Listen: "127.0.0.1:8095", PublicURL: "https://orch.example", Protocol: "proxy",
		TrustedProxies: []string{"not-a-cidr"},
		StaleAfter:     time.Minute, ReportRate: 60, KeyTTL: time.Hour, KeyRenewWindow: time.Minute,
		SampleRetention: time.Hour, AuditMaxBytes: 1}
	if err := cfg.validate(); err == nil {
		t.Fatal("invalid trusted proxy CIDR was accepted")
	}
}

func TestPlaintextGuard(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for _, tc := range []struct {
		remote, xff string
		off         bool
		want        int
	}{
		{"127.0.0.1:4000", "", false, http.StatusNoContent},
		{"192.168.1.9:4000", "", false, http.StatusNoContent}, // leak-allow: test address
		{"[fd00::2]:4000", "", false, http.StatusNoContent},   // leak-allow: test address
		{"8.8.8.8:4000", "", false, http.StatusForbidden},
		{"8.8.8.8:4000", "10.0.0.1", false, http.StatusForbidden}, // leak-allow: test address
		{"8.8.8.8:4000", "", true, http.StatusNoContent},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = tc.remote
		if tc.xff != "" {
			req.Header.Set("X-Forwarded-For", tc.xff)
		}
		rec := httptest.NewRecorder()
		plaintextGuard(ok, tc.off).ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("remote %s xff %q off %v: status %d, want %d", tc.remote, tc.xff, tc.off, rec.Code, tc.want)
		}
	}
}
