package spec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

const testManifest = `{
  "schema": "diy.orchestrator.integration/v1",
  "id": "diy-demo",
  "kind": "diy-demo",
  "path": "diy-demo",
  "name": "diy-demo",
  "class": "k-other",
  "nav_nodes": ["deployments"],
  "primary_metric": "demo.value",
  "dependencies": ["sh"],
  "min_version": "1.0.0",
  "install": {
    "script": "install.sh",
    "script_name": "diy-demo.sh",
    "console": "ignored"
  },
  "actions": [
    {
      "name": "demo.ping",
      "group": "Demo",
      "label": "Ping",
      "fields": [{"name": "message", "label": "Message", "type": "text", "required": true}]
    }
  ],
  "entity": {"kind": "widget", "label": "Widgets"},
  "panels": [
    {
      "title": "Widgets",
      "entity_kind": "widget",
      "columns": [
        {"label": "Name", "source": "name"},
        {"label": "Health", "source": "health"},
        {"label": "Status", "source": "state:status"},
        {"label": "Value", "source": "metric:value"}
      ]
    }
  ]
}`

func writeManifest(t *testing.T, dir, manifest, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "integration.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "install.sh"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadManifest(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, testManifest, "#!/bin/sh\nexit 0\n")
	items, errs := LoadDir(dir)
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	item := items[0]
	meta := item.Metadata()
	if meta.Kind != "diy-demo" || meta.Path != "diy-demo" || meta.Class != "k-other" {
		t.Fatalf("metadata = %+v", meta)
	}
	if got := item.NavNodes(); len(got) != 1 || got[0] != "deployments" {
		t.Fatalf("nav nodes = %v", got)
	}
	if item.PrimaryMetric() != "demo.value" {
		t.Fatalf("primary metric = %q", item.PrimaryMetric())
	}
	provider, ok := item.(integrations.DependencyProvider)
	if !ok {
		t.Fatal("manifest integration does not expose its dependencies")
	}
	if deps := provider.Dependencies(); len(deps) != 1 || deps[0] != "sh" {
		t.Fatalf("dependencies = %v", deps)
	}
	if provider.MinVersion() != "1.0.0" {
		t.Fatalf("min version = %q", provider.MinVersion())
	}
	install := item.Install()
	if install.ScriptName != "diy-demo.sh" || len(install.Script) == 0 {
		t.Fatalf("install = %+v", install)
	}
	actions := item.Actions()
	if len(actions) != 1 || actions[0].Name != "demo.ping" || len(actions[0].Fields) != 1 {
		t.Fatalf("actions = %+v", actions)
	}

	project := store.ProjectView{Report: &info.DeviceInfo{Entities: []info.Entity{{
		ID: "w1", Kind: "widget", Name: "W1", Health: "ok",
		States:  []info.State{{Key: "status", Value: "ready", Severity: "ok"}},
		Metrics: []info.Metric{{Key: "value", Value: 7, Unit: "count"}},
	}}}}
	entityMeta, ok := item.(integrations.EntityMetaProvider)
	if !ok {
		t.Fatal("manifest integration does not provide entity metadata")
	}
	label, count := entityMeta.EntityMeta(project)
	if label != "Widgets" || count != 1 {
		t.Fatalf("entity meta = %q %d", label, count)
	}
	panelProvider, ok := item.(integrations.PanelProvider)
	if !ok {
		t.Fatal("manifest integration does not provide panels")
	}
	panels := panelProvider.Panels(project)
	if len(panels) != 1 || len(panels[0].Rows) != 1 {
		t.Fatalf("panels = %+v", panels)
	}
	cells := panels[0].Rows[0].Cells
	if len(cells) != 4 || cells[0] != "W1" || cells[2] != "ready" || cells[3] != "7" {
		t.Fatalf("row = %v", cells)
	}
}

func TestLoadManifestRejectsBadDependencies(t *testing.T) {
	cases := map[string]string{
		"space-in-command": `{"schema":"diy.orchestrator.integration/v1","kind":"diy-demo","dependencies":["ffmpeg -version"]}`,
		"empty-command":    `{"schema":"diy.orchestrator.integration/v1","kind":"diy-demo","dependencies":[" "]}`,
		"bad-version":      `{"schema":"diy.orchestrator.integration/v1","kind":"diy-demo","min_version":"1.2-beta"}`,
	}
	for name, manifest := range cases {
		dir := t.TempDir()
		writeManifest(t, dir, manifest, "#!/bin/sh\n")
		if _, errs := LoadDir(dir); len(errs) == 0 {
			t.Errorf("%s: bad dependency declaration was accepted", name)
		}
	}
}

func TestLoadManifestRejectsBadSchemaAndEscape(t *testing.T) {
	dir := t.TempDir()
	bad := `{"schema":"other/v1","kind":"diy-demo"}`
	writeManifest(t, dir, bad, "#!/bin/sh\n")
	if _, errs := LoadDir(dir); len(errs) == 0 {
		t.Fatal("bad schema was accepted")
	}

	dir = t.TempDir()
	escape := `{
      "schema":"diy.orchestrator.integration/v1","kind":"diy-demo","path":"diy-demo",
      "install":{"script":"../escape.sh"}
    }`
	writeManifest(t, dir, escape, "#!/bin/sh\n")
	if _, errs := LoadDir(dir); len(errs) == 0 {
		t.Fatal("escaping install script was accepted")
	}
}

const pluginManifest = `{
  "schema": "diy.orchestrator.integration/v1",
  "kind": "diy-plugin",
  "path": "diy-plugin",
  "name": "diy-plugin",
  "class": "k-other",
  "plugin": {
    "command": "plugin.bin",
    "providers": ["entity_meta", "cameras"]
  }
}`

func TestPluginManifestWraps(t *testing.T) {
	dir := t.TempDir()
	writeManifest(t, dir, pluginManifest, "#!/bin/sh\nexit 0\n")
	item, err := LoadFile(filepath.Join(dir, "integration.json"))
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	wrapped, err := item.Item()
	if err != nil {
		t.Fatalf("Item: %v", err)
	}
	provider, ok := wrapped.(integrations.CapabilityProvider)
	if !ok {
		t.Fatal("wrapped integration does not declare capabilities")
	}
	if !provider.Provides(integrations.CapabilityEntityMeta) || !provider.Provides(integrations.CapabilityCameras) {
		t.Fatal("wrapped integration lost a declared provider")
	}
	if provider.Provides(integrations.CapabilityInference) {
		t.Fatal("wrapped integration claims inference it did not declare")
	}
	if _, ok := wrapped.(integrations.ManagedIntegration); !ok {
		t.Fatal("wrapped integration is not process-managed")
	}
}

func TestPluginManifestValidation(t *testing.T) {
	dir := t.TempDir()
	bad := []byte(`{
  "schema": "diy.orchestrator.integration/v1",
  "kind": "diy-plugin",
  "path": "diy-plugin",
  "name": "diy-plugin",
  "class": "k-other",
  "plugin": {"command": "plugin.bin", "providers": ["nope"]}
}`)
	if err := os.WriteFile(filepath.Join(dir, "integration.json"), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(filepath.Join(dir, "integration.json")); err == nil {
		t.Fatal("LoadFile accepted an unknown provider")
	}

	escape := []byte(`{
  "schema": "diy.orchestrator.integration/v1",
  "kind": "diy-plugin",
  "path": "diy-plugin",
  "name": "diy-plugin",
  "class": "k-other",
  "plugin": {"command": "../../plugin.bin", "providers": ["entity_meta"]}
}`)
	if err := os.WriteFile(filepath.Join(dir, "integration.json"), escape, 0o600); err != nil {
		t.Fatal(err)
	}
	item, err := LoadFile(filepath.Join(dir, "integration.json"))
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if _, err := item.Item(); err == nil {
		t.Fatal("Item accepted a command that escapes the integration directory")
	}
}
