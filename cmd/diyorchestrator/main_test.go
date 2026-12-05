package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
)

func TestLoadPepperRefusesToReplaceExistingState(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{"schema":"x","projects":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadPepper(dir); err == nil || !strings.Contains(err.Error(), "no pepper") {
		t.Fatalf("loadPepper = %v, want missing pepper error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pepper")); !os.IsNotExist(err) {
		t.Fatalf("pepper was created despite existing projects: %v", err)
	}
}

func TestLoadPepperCreatesOnEmptyState(t *testing.T) {
	dir := t.TempDir()
	pepper, err := loadPepper(dir)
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

func TestLoadPepperUsesEnvironmentOverride(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("ab", 32)
	t.Setenv("DIY_ORCHESTRATOR_PEPPER", want)
	pepper, err := loadPepper(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(pepper) != 32 {
		t.Fatalf("pepper length = %d", len(pepper))
	}
}

func TestValidatePosturePlaintextPublicURL(t *testing.T) {
	for _, tc := range []struct {
		name, listen, public string
		allow, wantErr       bool
	}{
		{"loopback relay, http private url", "127.0.0.1:8097", "http://10.0.0.5:8099", false, false}, // leak-allow: test address
		{"loopback relay, http CGNAT url", "127.0.0.1:8097", "http://100.64.0.1:8099", false, false}, // leak-allow: test address
		{"http public url", "127.0.0.1:8097", "http://8.8.8.8:8099", false, true},
		{"http public url, opted in", "127.0.0.1:8097", "http://8.8.8.8:8099", true, false},
		{"http link-local url", "127.0.0.1:8097", "http://169.254.1.1:8099", false, true}, // leak-allow: test address
		{"https public url", "127.0.0.1:8097", "https://orch.example", false, false},
		{"http loopback url", "127.0.0.1:8097", "http://127.0.0.1:8097", false, false},
		{"no public url on loopback", "127.0.0.1:8097", "", false, false},
		{"not a url", "127.0.0.1:8097", "orch.example", false, true},
	} {
		err := validatePosture(tc.listen, "", "", false, tc.allow, tc.public)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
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
