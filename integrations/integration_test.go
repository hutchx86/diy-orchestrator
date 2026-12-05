package integrations

import (
	"testing"

	"github.com/hutchx86/diy-orchestrator/internal/control"
)

type fake struct {
	meta    Metadata
	actions []control.Action
	install Install
	metric  string
	nav     []string
}

func (f fake) Metadata() Metadata         { return f.meta }
func (f fake) Actions() []control.Action  { return f.actions }
func (f fake) Install() Install           { return f.install }
func (f fake) GroupSummary(string) string { return "" }
func (f fake) PrimaryMetric() string      { return f.metric }
func (f fake) NavNodes() []string         { return f.nav }

func TestNewRejectsDuplicateKind(t *testing.T) {
	_, err := New(
		fake{meta: Metadata{Kind: "a", Path: "a", Name: "A", Class: "k-a"}},
		fake{meta: Metadata{Kind: "a", Path: "b", Name: "B", Class: "k-b"}},
	)
	if err == nil {
		t.Fatal("duplicate kind was accepted")
	}
}

func TestNewRejectsDuplicatePath(t *testing.T) {
	_, err := New(
		fake{meta: Metadata{Kind: "a", Path: "x", Name: "A", Class: "k-a"}},
		fake{meta: Metadata{Kind: "b", Path: "x", Name: "B", Class: "k-b"}},
	)
	if err == nil {
		t.Fatal("duplicate path was accepted")
	}
}

func TestNewRejectsEmptyInstaller(t *testing.T) {
	_, err := New(fake{
		meta:    Metadata{Kind: "a", Path: "a", Name: "A", Class: "k-a"},
		install: Install{ScriptName: "a.sh"},
	})
	if err == nil {
		t.Fatal("installer without a script was accepted")
	}
}

func TestRegistryFallsBackToCoreCatalog(t *testing.T) {
	reg, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.FindAction("diy-host", "host.update"); !ok {
		t.Fatal("core diy-host action is not reachable through the registry")
	}
	if len(reg.Actions("diy-host")) == 0 {
		t.Fatal("core diy-host catalog is empty")
	}
}

func TestDisableHidesIntegration(t *testing.T) {
	reg, err := New(fake{
		meta: Metadata{Kind: "a", Path: "a", Name: "A", Class: "k-a"},
		install: Install{
			ScriptName: "a.sh",
			Script:     []byte("#!/bin/sh\n"),
			Host:       HostInstall{Installer: "/install/a.sh"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.SetEnabled("a", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Get("a"); ok {
		t.Fatal("disabled integration is still returned by Get")
	}
	if len(reg.Types()) != 0 {
		t.Fatal("disabled integration is still in the catalog")
	}
	if _, ok := reg.Install("a"); ok {
		t.Fatal("disabled integration still has an installer")
	}
	if len(reg.Installs()) != 0 || len(reg.HostDeployKinds()) != 0 || len(reg.KindOrder()) != 0 {
		t.Fatal("disabled integration is still offered to the host or group order")
	}
	if got := reg.Class("a"); got != "k-other" {
		t.Fatalf("class = %q, want k-other", got)
	}
	if err := reg.SetEnabled("missing", false); err == nil {
		t.Fatal("unknown kind was accepted")
	}
	if err := reg.SetEnabled("a", true); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Get("a"); !ok {
		t.Fatal("reenabled integration is missing")
	}
}

func TestReferencesNodeFollowsEnablement(t *testing.T) {
	reg, err := New(fake{
		meta: Metadata{Kind: "a", Path: "a", Name: "A", Class: "k-a"},
		nav:  []string{"deployments"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reg.ReferencesNode("deployments") {
		t.Fatal("enabled integration should reference deployments")
	}
	if err := reg.SetEnabled("a", false); err != nil {
		t.Fatal(err)
	}
	if reg.ReferencesNode("deployments") {
		t.Fatal("disabled integration still references deployments")
	}
	if err := reg.SetEnabled("a", true); err != nil {
		t.Fatal(err)
	}
	if !reg.ReferencesNode("deployments") {
		t.Fatal("reenabled integration lost its nav reference")
	}
}

func TestKindOrderAndClassFallback(t *testing.T) {
	reg, err := New(
		fake{meta: Metadata{Kind: "low", Path: "low", Name: "Low", Class: "k-low", GroupOrder: 20}},
		fake{meta: Metadata{Kind: "high", Path: "high", Name: "High", Class: "k-high", GroupOrder: 10}},
	)
	if err != nil {
		t.Fatal(err)
	}
	order := reg.KindOrder()
	if len(order) != 2 || order[0] != "high" || order[1] != "low" {
		t.Fatalf("order = %v, want [high low]", order)
	}
	if got := reg.Class("missing"); got != "k-other" {
		t.Fatalf("class fallback = %q", got)
	}
}
