package builtin

import "testing"

func TestCatalogsCoverIntegrations(t *testing.T) {
	reg := MustNew()
	for _, kind := range []string{"diy-sdwan", "diy-port", "diy-key"} {
		if len(reg.Actions(kind)) == 0 {
			t.Errorf("%s has no actions", kind)
		}
	}
}

func TestSdwanCatalogShape(t *testing.T) {
	reg := MustNew()
	if _, ok := reg.FindAction("diy-sdwan", "fritzbox.add"); ok {
		t.Fatal("fritzbox.add should not be in the catalog")
	}
	create, ok := reg.FindAction("diy-sdwan", "site.create")
	if !ok {
		t.Fatal("site.create is missing")
	}
	fields := map[string]bool{}
	for _, f := range create.Fields {
		fields[f.Name] = true
	}
	if fields["kind"] {
		t.Error("site.create should not offer a Fritz kind")
	}
	for _, want := range []string{"console_cert_url", "exposure", "exposure_peers"} {
		if !fields[want] {
			t.Errorf("site.create is missing %q", want)
		}
	}
	update, ok := reg.FindAction("diy-sdwan", "site.update")
	if !ok {
		t.Fatal("site.update is missing")
	}
	for _, f := range update.Fields {
		if f.Name == "role" || f.Name == "kind" {
			t.Fatalf("site.update still offers %q", f.Name)
		}
	}
}

func TestSettingsIntervalCatalog(t *testing.T) {
	reg := MustNew()
	for _, kind := range []string{"diy-port", "diy-key"} {
		action, ok := reg.FindAction(kind, "settings.set_interval")
		if !ok {
			t.Errorf("%s has no settings.set_interval", kind)
			continue
		}
		if len(action.Fields) != 1 || action.Fields[0].Name != "seconds" || action.Fields[0].Type != "number" {
			t.Errorf("%s fields = %+v", kind, action.Fields)
		}
	}
}

func TestHostDeployKinds(t *testing.T) {
	reg := MustNew()
	want := []string{"diy-port", "diy-key", "diy-sdwan"}
	got := reg.HostDeployKinds()
	if len(got) != len(want) {
		t.Fatalf("HostDeployKinds = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("HostDeployKinds = %v, want %v", got, want)
		}
	}
	if install, ok := reg.Install("diy-switch"); !ok || install.Host.Installer != "" {
		t.Fatal("diy-switch should exist without a host installer")
	}
	if !reg.ReferencesNode("hosts") {
		t.Fatal("the host manager should contribute the hosts nav node")
	}
	for _, meta := range reg.Types() {
		if meta.Kind == "diy-host" {
			t.Fatal("the host manager must not appear in the deployment catalog")
		}
	}
}

func TestInstallScripts(t *testing.T) {
	reg := MustNew()
	for _, kind := range []string{"diy-port", "diy-key", "diy-sdwan", "diy-host"} {
		install, ok := reg.Install(kind)
		if !ok || len(install.Script) == 0 {
			t.Errorf("%s has no installer script", kind)
		}
		if install.ScriptName == "" {
			t.Errorf("%s has no installer name", kind)
		}
	}
}

func TestRetryActionCatalog(t *testing.T) {
	reg := MustNew()
	for _, kind := range []string{"diy-port", "diy-sdwan", "diy-host"} {
		action, ok := reg.FindAction(kind, "orchestrator.retry")
		if !ok {
			t.Errorf("%s has no orchestrator.retry action", kind)
			continue
		}
		if action.Destructive || action.Interruptive {
			t.Errorf("%s orchestrator.retry must not need confirmation", kind)
		}
	}
	if _, ok := reg.FindAction("diy-key", "orchestrator.retry"); ok {
		t.Error("diy-key must not gain the retry action")
	}
}
