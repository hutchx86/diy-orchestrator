package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "targets.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad(t *testing.T) {
	p := writeConfig(t, `{
	  "schema": "diy.orchestrator.targets/v1",
	  "poll_interval_seconds": 30,
	  "targets": [
	    {"name":"hub","kind":"diy-sdwan","url":"https://hub.example/","token_env":"HUB_TOKEN","ca_sha256":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	  ]
	}`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(c.Targets) != 1 {
		t.Fatalf("targets = %d, want 1", len(c.Targets))
	}
	if got := c.Interval(); got != 30*time.Second {
		t.Fatalf("Interval = %v, want 30s", got)
	}
	if got := c.Targets[0].InfoURL(); got != "https://hub.example/api/v1/info" {
		t.Fatalf("InfoURL = %q", got)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	p := writeConfig(t, `{"targets":[{"name":"a","kind":"k","url":"https://x","bogus":1}]}`)
	if _, err := Load(p); err == nil {
		t.Fatal("expected unknown-field error")
	}
}

func TestValidateRejectsDuplicates(t *testing.T) {
	c := Config{Targets: []Target{
		{Name: "a", Kind: "k", URL: "https://x"},
		{Name: "a", Kind: "k", URL: "https://y"},
	}}
	if err := c.Validate(); err == nil {
		t.Fatal("expected duplicate-name error")
	}
}

func TestValidateRejectsBadPin(t *testing.T) {
	c := Config{Targets: []Target{{Name: "a", Kind: "k", URL: "https://x", CASHA256: "sha256:nothex"}}}
	if err := c.Validate(); err == nil {
		t.Fatal("expected pin error")
	}
}

func TestIntervalDefault(t *testing.T) {
	c := Config{}
	if got := c.Interval(); got != DefaultPollInterval {
		t.Fatalf("Interval = %v, want %v", got, DefaultPollInterval)
	}
}

func TestTokenFromEnv(t *testing.T) {
	t.Setenv("DIY_TEST_TOKEN", "secret")
	tgt := Target{TokenEnv: "DIY_TEST_TOKEN"}
	if got := tgt.Token(); got != "secret" {
		t.Fatalf("Token = %q", got)
	}
}
