package integrations

import (
	"testing"

	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

// capabilityItem implements every optional provider but declares only the
// capabilities in caps. The registry must trust the declaration, not the method
// set; a sidecar wrapper always implements every method.
type capabilityItem struct {
	kind string
	caps map[string]bool
}

func (i capabilityItem) Metadata() Metadata {
	return Metadata{Kind: i.kind, Path: i.kind, Name: i.kind, Class: "k-other"}
}
func (i capabilityItem) Actions() []control.Action { return nil }
func (i capabilityItem) Install() Install          { return Install{} }
func (i capabilityItem) GroupSummary(string) string {
	return ""
}
func (i capabilityItem) PrimaryMetric() string { return "" }
func (i capabilityItem) NavNodes() []string    { return []string{"deployments"} }
func (i capabilityItem) Provides(capability string) bool {
	return i.caps[capability]
}

func (i capabilityItem) EntityMeta(store.ProjectView) (string, int) { return "", 0 }
func (i capabilityItem) Panels(store.ProjectView) []Panel           { return nil }
func (i capabilityItem) Sites(store.ProjectView) []Site             { return nil }
func (i capabilityItem) ExposureEditor(store.ProjectView, Site) ExposureView {
	return ExposureView{}
}
func (i capabilityItem) Routes(store.ProjectView, Site) []RouteView   { return nil }
func (i capabilityItem) Cameras(store.ProjectView) []Camera           { return nil }
func (i capabilityItem) ApplyCameraNames([]Camera, map[string]string) {}
func (i capabilityItem) Inference(store.ProjectView) *Inference       { return nil }

func TestRegistryGatesOnDeclaredCapabilities(t *testing.T) {
	item := capabilityItem{
		kind: "diy-test",
		caps: map[string]bool{CapabilityEntityMeta: true},
	}
	reg, err := New(item)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, ok := reg.EntityMetaFor("diy-test"); !ok {
		t.Fatal("declared entity_meta capability is not available")
	}
	for name, check := range map[string]func() bool{
		"panels":    func() bool { _, ok := reg.PanelsFor("diy-test"); return ok },
		"sites":     func() bool { _, ok := reg.Sites("diy-test"); return ok },
		"cameras":   func() bool { _, ok := reg.Cameras("diy-test"); return ok },
		"inference": func() bool { _, ok := reg.InferenceFor("diy-test"); return ok },
	} {
		if check() {
			t.Errorf("%s is available but was not declared", name)
		}
	}

	if err := reg.SetEnabled("diy-test", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.EntityMetaFor("diy-test"); ok {
		t.Fatal("disabled integration still exposes entity_meta")
	}
}
