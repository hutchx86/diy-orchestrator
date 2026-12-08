package plugin

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

const helperEnv = "DIY_ORCH_PLUGIN_TEST_HELPER"

type helperHandler struct{}

func (helperHandler) Providers() []string {
	return []string{
		integrations.CapabilityEntityMeta,
		integrations.CapabilityPanels,
		integrations.CapabilityInference,
	}
}

func (helperHandler) EntityMeta(Project) (string, int) { return "Cameras", 2 }

func (helperHandler) Panels(Project) []integrations.Panel {
	return []integrations.Panel{{Title: "Widgets"}}
}

func (helperHandler) Inference(Project) *integrations.Inference {
	return &integrations.Inference{Title: "Inference"}
}

// TestPluginHelperProcess is the child side. The parent re-executes the test
// binary with -test.run pointed at this function.
func TestPluginHelperProcess(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		return
	}
	if err := Serve(helperHandler{}, os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func helperConfig(t *testing.T, providers ...string) Config {
	t.Helper()
	return Config{
		Kind:          "diy-test",
		Command:       os.Args[0],
		Args:          []string{"-test.run=^TestPluginHelperProcess$"},
		Dir:           ".",
		Providers:     providers,
		AllowExternal: true,
		Env:           []string{helperEnv + "=1"},
	}
}

func TestPluginEnvExcludesSecrets(t *testing.T) {
	t.Setenv("DIY_ORCHESTRATOR_PEPPER", "super-secret-pepper")
	t.Setenv("DIY_ORCHESTRATOR_SESSION_KEY", "super-secret-session")
	t.Setenv("PATH", "/usr/bin")
	env := strings.Join(pluginEnv(Config{Kind: "diy-test", Env: []string{"EXTRA_FLAG=1"}}), "\n")
	if strings.Contains(env, "super-secret") {
		t.Fatalf("plugin environment contains a secret:\n%s", env)
	}
	if !strings.Contains(env, "PATH=/usr/bin") {
		t.Fatalf("plugin environment lost PATH:\n%s", env)
	}
	if !strings.Contains(env, "EXTRA_FLAG=1") {
		t.Fatalf("plugin environment lost the explicit entry:\n%s", env)
	}
	if !strings.Contains(env, "DIY_ORCH_PLUGIN_CONTRACT="+Contract) {
		t.Fatalf("plugin environment lost the contract:\n%s", env)
	}
}

func TestClientRoundTripAndLifecycle(t *testing.T) {
	client, err := NewClient(helperConfig(t,
		integrations.CapabilityEntityMeta, integrations.CapabilityPanels, integrations.CapabilityInference))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if client.Running() {
		t.Fatal("client reports running before Start")
	}
	if err := client.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !client.Running() {
		t.Fatal("client does not report running after Start")
	}

	var meta EntityMetaResult
	params := EntityMetaParams{Project: Project{ID: "p1", Name: "port-1"}}
	if err := client.Call(MethodEntityMeta, params, &meta, 2*time.Second); err != nil {
		t.Fatalf("entity_meta: %v", err)
	}
	if meta.Label != "Cameras" || meta.Count != 2 {
		t.Fatalf("entity_meta = %+v", meta)
	}

	var panels PanelsResult
	if err := client.Call(MethodPanels, PanelsParams{Project: params.Project}, &panels, 2*time.Second); err != nil {
		t.Fatalf("panels: %v", err)
	}
	if len(panels.Panels) != 1 || panels.Panels[0].Title != "Widgets" {
		t.Fatalf("panels = %+v", panels.Panels)
	}

	var inference InferenceResult
	if err := client.Call(MethodInference, InferenceParams{Project: params.Project}, &inference, 2*time.Second); err != nil {
		t.Fatalf("inference: %v", err)
	}
	if inference.Inference == nil || inference.Inference.Title != "Inference" {
		t.Fatalf("inference = %+v", inference.Inference)
	}

	if err := client.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if client.Running() {
		t.Fatal("client still running after Stop")
	}
	if err := client.Call(MethodEntityMeta, params, &meta, time.Second); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("call after Stop = %v, want ErrNotRunning", err)
	}
}

func TestClientRejectsMissingProvider(t *testing.T) {
	client, err := NewClient(helperConfig(t, integrations.CapabilityCameras))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	err = client.Start()
	if err == nil {
		client.Stop()
		t.Fatal("Start accepted a plugin that does not provide cameras")
	}
	if !strings.Contains(err.Error(), "does not provide") {
		t.Fatalf("Start error = %v", err)
	}
	if client.Running() {
		t.Fatal("failed handshake left the process running")
	}
}

type stubBase struct{}

func (stubBase) Metadata() integrations.Metadata {
	return integrations.Metadata{Kind: "diy-test", Path: "diy-test", Name: "Test", Class: "k-other"}
}
func (stubBase) Actions() []control.Action     { return nil }
func (stubBase) Install() integrations.Install { return integrations.Install{} }
func (stubBase) GroupSummary(string) string    { return "" }
func (stubBase) PrimaryMetric() string         { return "" }
func (stubBase) NavNodes() []string            { return []string{"deployments"} }

func TestIntegrationWrapper(t *testing.T) {
	cfg := helperConfig(t, integrations.CapabilityEntityMeta, integrations.CapabilityPanels, integrations.CapabilityInference)
	wrapped, err := New(stubBase{}, cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if !wrapped.Provides(integrations.CapabilityEntityMeta) {
		t.Fatal("wrapper lost entity_meta")
	}
	if wrapped.Provides(integrations.CapabilityCameras) {
		t.Fatal("wrapper claims cameras it did not declare")
	}
	if err := wrapped.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer wrapped.Stop()

	project := store.ProjectView{ID: "p1", Name: "port-1"}
	label, count := wrapped.EntityMeta(project)
	if label != "Cameras" || count != 2 {
		t.Fatalf("EntityMeta = %q, %d", label, count)
	}
	if panels := wrapped.Panels(project); len(panels) != 1 || panels[0].Title != "Widgets" {
		t.Fatalf("Panels = %+v", panels)
	}
	if inference := wrapped.Inference(project); inference == nil || inference.Title != "Inference" {
		t.Fatalf("Inference = %+v", inference)
	}
	if cameras := wrapped.Cameras(project); cameras != nil {
		t.Fatalf("Cameras = %+v, want nil when not declared", cameras)
	}
}
