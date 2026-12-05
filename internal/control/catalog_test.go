package control_test

import (
	"reflect"
	"testing"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
	"github.com/hutchx86/diy-orchestrator/internal/control"
)

func TestNormalizeRouteToggle(t *testing.T) {
	a, ok := builtin.MustNew().FindAction("diy-sdwan", "routes.set_enabled")
	if !ok {
		t.Fatal("action not found")
	}
	out, err := control.Normalize(a, map[string]any{
		"site_id": "site-a", "peer_id": "peer-b", "enabled": "false",
	})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if out["enabled"] != false {
		t.Fatalf("enabled = %#v", out["enabled"])
	}
}

func TestNormalizeListAndSelect(t *testing.T) {
	a, _ := builtin.MustNew().FindAction("diy-sdwan", "site.create")
	out, err := control.Normalize(a, map[string]any{
		"id": "x", "name": "X", "console_addr": "192.0.2.1", "api_key": "secret",
		"role": "spoke", "lan_subnets": "192.0.2.0/24\n198.51.100.0/24",
	})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	want := []string{"192.0.2.0/24", "198.51.100.0/24"}
	if !reflect.DeepEqual(out["lan_subnets"], want) {
		t.Fatalf("subnets = %#v", out["lan_subnets"])
	}
}

func TestNormalizeRejects(t *testing.T) {
	a, _ := builtin.MustNew().FindAction("diy-sdwan", "routes.set_enabled")
	cases := []map[string]any{
		{"site_id": "a", "peer_id": "b"},                                // missing required bool
		{"site_id": "a", "peer_id": "b", "enabled": true, "extra": "x"}, // unknown field
		{"site_id": "a", "peer_id": "b", "enabled": "maybe"},            // bad bool
	}
	for i, params := range cases {
		if _, err := control.Normalize(a, params); err == nil {
			t.Errorf("case %d: expected an error", i)
		}
	}
}

func TestNormalizeSelectRejectsUnknown(t *testing.T) {
	a, _ := builtin.MustNew().FindAction("diy-sdwan", "site.create")
	if _, err := control.Normalize(a, map[string]any{
		"id": "x", "name": "x", "console_addr": "192.0.2.1", "api_key": "k", "role": "ring",
	}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestCatalogCoversKinds(t *testing.T) {
	reg := builtin.MustNew()
	for _, kind := range []string{"diy-sdwan", "diy-port", "diy-key"} {
		if len(reg.Actions(kind)) == 0 {
			t.Errorf("%s has no actions", kind)
		}
	}
	reboot, ok := reg.FindAction("diy-key", "host.reboot")
	if !ok {
		t.Fatal("diy-key reboot action missing")
	}
	if !reboot.Interruptive || reboot.Destructive {
		t.Fatalf("host.reboot = %+v, want interruptive but not destructive", reboot)
	}
}

func TestSecretFields(t *testing.T) {
	a, _ := builtin.MustNew().FindAction("diy-sdwan", "site.create")
	secrets := control.SecretFields(a)
	if len(secrets) != 1 || secrets[0] != "api_key" {
		t.Fatalf("secrets = %#v", secrets)
	}
}

func TestHostDeployCatalog(t *testing.T) {
	reg := builtin.MustNew()
	a, ok := reg.FindAction("diy-host", "host.deploy")
	if !ok {
		t.Fatal("host.deploy action missing")
	}
	if !a.Interruptive || a.Destructive || !a.LongRunning {
		t.Fatalf("host.deploy = %+v, want interruptive, non-destructive and long-running", a)
	}
	secrets := control.SecretFields(a)
	if len(secrets) != 1 || secrets[0] != "token" {
		t.Fatalf("secrets = %#v", secrets)
	}
	if _, err := control.Normalize(a, map[string]any{
		"project_id": "p1", "project_name": "Port One", "kind": "diy-port",
		"token": "diyoe_test", "console": "192.0.2.1",
	}); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	// The kind field is populated from the integration registry, so Normalize
	// accepts any non-empty value and the host agent is the validator.
	if _, err := control.Normalize(a, map[string]any{
		"project_id": "p1", "project_name": "Switch", "kind": "diy-switch",
		"token": "diyoe_test",
	}); err != nil {
		t.Fatalf("dynamic kind was rejected: %v", err)
	}
	if _, ok := reg.FindAction("diy-host", "host.undeploy"); !ok {
		t.Fatal("host.undeploy action missing")
	}
	kinds := reg.HostDeployKinds()
	for _, want := range []string{"diy-port", "diy-key", "diy-sdwan"} {
		found := false
		for _, kind := range kinds {
			if kind == want {
				found = true
			}
		}
		if !found {
			t.Errorf("HostDeployKinds missing %s: %v", want, kinds)
		}
	}
	for _, kind := range kinds {
		if kind == "diy-switch" {
			t.Errorf("HostDeployKinds should not include diy-switch: %v", kinds)
		}
	}
}
