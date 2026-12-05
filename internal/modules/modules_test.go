package modules

import (
	"strings"
	"testing"
)

func core() []Node {
	return []Node{{Key: "fleet", Label: "Overview", Route: "/", Order: 10, Kind: Builtin}}
}

func module(id string, nodes []Node, sections []Section, refs ...string) Module {
	return Module{ID: id, Version: "1", Nodes: nodes, Sections: sections, References: refs}
}

func section(node, key, label string) Section {
	return Section{NodeKey: node, Key: key, Label: label, Template: key + "_panel"}
}

func mustNew(t *testing.T, mods ...Module) *Registry {
	t.Helper()
	reg, err := New(core(), mods)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return reg
}

func navKeys(items []NavItem) []string {
	var keys []string
	for _, item := range items {
		keys = append(keys, item.Key)
	}
	return keys
}

func TestVisibilityTracksEnabledModules(t *testing.T) {
	reg := mustNew(t, module("targets",
		[]Node{{Key: "targets", Label: "Targets", Route: "/targets", Order: 20, Kind: SectionHost}},
		[]Section{section("targets", "list", "Targets")},
	))

	if !reg.Visible("targets") {
		t.Fatal("targets should be visible while its module is enabled")
	}
	if got := navKeys(reg.Nav()); len(got) != 2 || got[0] != "fleet" || got[1] != "targets" {
		t.Fatalf("nav = %v, want [fleet targets]", got)
	}

	if err := reg.SetEnabled("targets", false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if reg.Visible("targets") {
		t.Fatal("targets should be hidden while its module is disabled")
	}
	if got := navKeys(reg.Nav()); len(got) != 1 || got[0] != "fleet" {
		t.Fatalf("nav = %v, want [fleet]", got)
	}

	// The route must still exist so enabling the module later does not need a
	// restart.
	if _, ok := reg.ByRoute("/targets"); !ok {
		t.Fatal("disabled module route should still resolve")
	}
}

func TestReferenceKeepsNodeVisible(t *testing.T) {
	reg := mustNew(t,
		module("owner",
			[]Node{{Key: "targets", Label: "Targets", Route: "/targets", Order: 20, Kind: SectionHost}},
			[]Section{section("targets", "list", "Owned targets")},
		),
		module("linker", nil, nil, "targets"),
	)

	if err := reg.SetEnabled("owner", false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if !reg.Visible("targets") {
		t.Fatal("a reference alone should keep the node visible")
	}
	if got := reg.Sections("targets"); len(got) != 0 {
		t.Fatalf("sections = %d, want 0", len(got))
	}

	if err := reg.SetEnabled("linker", false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if reg.Visible("targets") {
		t.Fatal("node should be hidden when no contributor is enabled")
	}
}

func TestSharedNodeMergesIntoOneNavItem(t *testing.T) {
	reg := mustNew(t,
		module("mod-a",
			[]Node{{Key: "targets", Label: "Targets A", Route: "/targets", Order: 20, Kind: SectionHost}},
			[]Section{section("targets", "list", "A targets")},
		),
		module("mod-b",
			[]Node{{Key: "targets", Label: "Targets B", Route: "/targets", Order: 20, Kind: SectionHost}},
			[]Section{section("targets", "list", "B targets")},
		),
	)

	nav := reg.Nav()
	if len(nav) != 2 {
		t.Fatalf("nav has %d items, want 2", len(nav))
	}
	if nav[1].Key != "targets" || nav[1].Label != "Targets A" {
		t.Fatalf("merged node = %+v, want key targets and the lower module id label", nav[1])
	}
	sections := reg.Sections("targets")
	if len(sections) != 2 || sections[0].ModuleID != "mod-a" || sections[1].ModuleID != "mod-b" {
		t.Fatalf("sections = %+v, want mod-a then mod-b", sections)
	}
}

func TestRouteCollisionRejected(t *testing.T) {
	_, err := New(core(), []Module{module("clash",
		[]Node{{Key: "clash", Label: "Clash", Route: "/", Kind: SectionHost}},
		[]Section{section("clash", "list", "Clash")},
	)})
	if err == nil || !strings.Contains(err.Error(), "already belongs") {
		t.Fatalf("err = %v, want a route collision", err)
	}
}

func TestSharedNodeRouteMismatchRejected(t *testing.T) {
	_, err := New(core(), []Module{
		module("mod-a", []Node{{Key: "targets", Label: "Targets", Route: "/targets", Kind: SectionHost}}, nil),
		module("mod-b", []Node{{Key: "targets", Label: "Targets", Route: "/other", Kind: SectionHost}}, nil),
	})
	if err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("err = %v, want a route conflict", err)
	}
}

func TestSharedNodeParentMismatchRejected(t *testing.T) {
	_, err := New(core(), []Module{
		module("mod-a", []Node{
			{Key: "targets", Label: "Targets", Route: "/targets", Kind: SectionHost},
			{Key: "one", Parent: "targets", Label: "One", Route: "/one", Kind: SectionHost},
		}, nil),
		module("mod-b", []Node{{Key: "targets", Parent: "one", Label: "Targets", Route: "/targets", Kind: SectionHost}}, nil),
	})
	if err == nil || !strings.Contains(err.Error(), "parent") {
		t.Fatalf("err = %v, want a parent conflict", err)
	}
}

func TestParentCycleRejected(t *testing.T) {
	_, err := New(core(), []Module{module("cycle", []Node{
		{Key: "a", Parent: "b", Label: "A", Route: "/a", Kind: SectionHost},
		{Key: "b", Parent: "a", Label: "B", Route: "/b", Kind: SectionHost},
	}, nil)})
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("err = %v, want a parent cycle", err)
	}
}

func TestModuleNodeMustBeSectionHost(t *testing.T) {
	_, err := New(core(), []Module{module("bad",
		[]Node{{Key: "bad", Label: "Bad", Route: "/bad", Kind: Builtin}}, nil)})
	if err == nil || !strings.Contains(err.Error(), "section-host") {
		t.Fatalf("err = %v, want a section-host requirement", err)
	}
}

func TestDuplicateSectionKeyRejected(t *testing.T) {
	_, err := New(core(), []Module{module("dup",
		[]Node{{Key: "targets", Label: "Targets", Route: "/targets", Kind: SectionHost}},
		[]Section{section("targets", "list", "One"), section("targets", "list", "Two")},
	)})
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("err = %v, want a duplicate section error", err)
	}
}

func TestUnknownReferenceRejected(t *testing.T) {
	_, err := New(core(), []Module{module("linker", nil, nil, "missing")})
	if err == nil || !strings.Contains(err.Error(), "unknown node") {
		t.Fatalf("err = %v, want an unknown node error", err)
	}
}

func TestSectionOnBuiltinNodeRejected(t *testing.T) {
	_, err := New(core(), []Module{module("ext", nil, []Section{section("fleet", "list", "Fleet")})})
	if err == nil || !strings.Contains(err.Error(), "builtin") {
		t.Fatalf("err = %v, want a builtin section error", err)
	}
}

func TestChildNodesRenderUnderTheirParent(t *testing.T) {
	reg := mustNew(t, module("tree",
		[]Node{
			{Key: "targets", Label: "Targets", Route: "/targets", Order: 20, Kind: SectionHost},
			{Key: "active", Parent: "targets", Label: "Active", Route: "/targets/active", Order: 10, Kind: SectionHost},
		},
		[]Section{
			section("targets", "list", "Targets"),
			section("active", "list", "Active"),
		},
	))

	nav := reg.Nav()
	if len(nav) != 2 {
		t.Fatalf("nav has %d top-level items, want 2", len(nav))
	}
	if nav[1].Key != "targets" {
		t.Fatalf("second item = %q, want targets", nav[1].Key)
	}
	if len(nav[1].Children) != 1 || nav[1].Children[0].Key != "active" {
		t.Fatalf("children = %+v, want [active]", nav[1].Children)
	}
}

func TestSetEnabledUnknownModule(t *testing.T) {
	reg := mustNew(t)
	if err := reg.SetEnabled("missing", true); err == nil {
		t.Fatal("SetEnabled should reject an unknown module")
	}
}

func TestGatedBuiltinFollowsGate(t *testing.T) {
	reg, err := New([]Node{
		{Key: "fleet", Label: "Overview", Route: "/", Order: 10, Kind: Builtin},
		{Key: "deployments", Label: "Deployments", Route: "/deployments", Order: 20, Kind: GatedBuiltin},
	}, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := navKeys(reg.Nav()); len(got) != 1 || got[0] != "fleet" {
		t.Fatalf("nav without a gate = %v, want [fleet]", got)
	}
	gate := func(node Node) bool { return node.Key == "deployments" }
	if got := navKeys(reg.NavWithGate(gate)); len(got) != 2 || got[1] != "deployments" {
		t.Fatalf("nav with a gate = %v, want [fleet deployments]", got)
	}
	if !reg.VisibleWithGate("deployments", gate) {
		t.Fatal("gated node should be visible when the gate allows it")
	}
	if reg.Visible("deployments") {
		t.Fatal("gated node should be hidden without a gate")
	}
}

func TestAllNodesIncludesHiddenModules(t *testing.T) {
	reg := mustNew(t, module("targets",
		[]Node{{Key: "targets", Label: "Targets", Route: "/targets", Kind: SectionHost}},
		[]Section{section("targets", "list", "Targets")},
	))
	if err := reg.SetEnabled("targets", false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	var found bool
	for _, node := range reg.AllNodes() {
		if node.Key == "targets" {
			found = true
		}
	}
	if !found {
		t.Fatal("AllNodes should include disabled module nodes")
	}
}
