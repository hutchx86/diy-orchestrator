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
}

func (f fake) Metadata() Metadata         { return f.meta }
func (f fake) Actions() []control.Action  { return f.actions }
func (f fake) Install() Install           { return f.install }
func (f fake) GroupSummary(string) string { return "" }
func (f fake) PrimaryMetric() string      { return f.metric }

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
