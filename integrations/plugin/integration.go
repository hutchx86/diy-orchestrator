package plugin

import (
	"fmt"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

const callTimeout = 10 * time.Second

// Integration wraps a manifest-backed integration with a sidecar process for
// its dynamic view providers. Static metadata, actions and install data stay in
// the manifest.
type Integration struct {
	base      integrations.Integration
	client    *Client
	providers map[string]bool
}

// New builds the wrapper. It does not start the process.
func New(base integrations.Integration, cfg Config) (*Integration, error) {
	if cfg.Kind == "" {
		cfg.Kind = base.Metadata().Kind
	}
	if cfg.Kind != base.Metadata().Kind {
		return nil, fmt.Errorf("plugin: kind %q does not match manifest %q", cfg.Kind, base.Metadata().Kind)
	}
	client, err := NewClient(cfg)
	if err != nil {
		return nil, err
	}
	providers := make(map[string]bool, len(cfg.Providers))
	for _, provider := range cfg.Providers {
		providers[provider] = true
	}
	return &Integration{base: base, client: client, providers: providers}, nil
}

// Provides implements integrations.CapabilityProvider.
func (p *Integration) Provides(capability string) bool {
	return p.providers[capability]
}

func (p *Integration) Metadata() integrations.Metadata { return p.base.Metadata() }
func (p *Integration) Actions() []control.Action       { return p.base.Actions() }
func (p *Integration) Install() integrations.Install   { return p.base.Install() }
func (p *Integration) GroupSummary(group string) string {
	return p.base.GroupSummary(group)
}
func (p *Integration) PrimaryMetric() string { return p.base.PrimaryMetric() }
func (p *Integration) NavNodes() []string    { return p.base.NavNodes() }

// Start launches the sidecar and checks the handshake.
func (p *Integration) Start() error { return p.client.Start() }

// Stop terminates the sidecar.
func (p *Integration) Stop() error { return p.client.Stop() }

// Running reports whether the sidecar is alive.
func (p *Integration) Running() bool { return p.client.Running() }

func (p *Integration) EntityMeta(project store.ProjectView) (string, int) {
	if !p.Provides(integrations.CapabilityEntityMeta) {
		return "", 0
	}
	var result EntityMetaResult
	if err := p.client.Call(MethodEntityMeta, EntityMetaParams{Project: ProjectFromView(project)}, &result, callTimeout); err != nil {
		p.client.logf("%v", err)
		return "", 0
	}
	return result.Label, result.Count
}

func (p *Integration) Panels(project store.ProjectView) []integrations.Panel {
	if !p.Provides(integrations.CapabilityPanels) {
		return nil
	}
	var result PanelsResult
	if err := p.client.Call(MethodPanels, PanelsParams{Project: ProjectFromView(project)}, &result, callTimeout); err != nil {
		p.client.logf("%v", err)
		return nil
	}
	return result.Panels
}

func (p *Integration) Sites(project store.ProjectView) []integrations.Site {
	if !p.Provides(integrations.CapabilitySites) {
		return nil
	}
	var result SitesResult
	if err := p.client.Call(MethodSites, SitesParams{Project: ProjectFromView(project)}, &result, callTimeout); err != nil {
		p.client.logf("%v", err)
		return nil
	}
	return result.Sites
}

func (p *Integration) ExposureEditor(project store.ProjectView, site integrations.Site) integrations.ExposureView {
	if !p.Provides(integrations.CapabilitySites) {
		return integrations.ExposureView{}
	}
	var result ExposureResult
	params := ExposureParams{Project: ProjectFromView(project), Site: site}
	if err := p.client.Call(MethodExposure, params, &result, callTimeout); err != nil {
		p.client.logf("%v", err)
		return integrations.ExposureView{}
	}
	return result.View
}

func (p *Integration) Routes(project store.ProjectView, site integrations.Site) []integrations.RouteView {
	if !p.Provides(integrations.CapabilitySites) {
		return nil
	}
	var result RoutesResult
	params := RoutesParams{Project: ProjectFromView(project), Site: site}
	if err := p.client.Call(MethodRoutes, params, &result, callTimeout); err != nil {
		p.client.logf("%v", err)
		return nil
	}
	return result.Routes
}

func (p *Integration) Cameras(project store.ProjectView) []integrations.Camera {
	if !p.Provides(integrations.CapabilityCameras) {
		return nil
	}
	var result CamerasResult
	if err := p.client.Call(MethodCameras, CamerasParams{Project: ProjectFromView(project)}, &result, callTimeout); err != nil {
		p.client.logf("%v", err)
		return nil
	}
	return result.Cameras
}

func (p *Integration) ApplyCameraNames(cameras []integrations.Camera, names map[string]string) {
	if !p.Provides(integrations.CapabilityCameras) {
		return
	}
	var result CamerasResult
	params := ApplyCameraNamesParams{Cameras: cameras, Names: names}
	if err := p.client.Call(MethodApplyCameraNames, params, &result, callTimeout); err != nil {
		p.client.logf("%v", err)
		return
	}
	for i := range cameras {
		if i < len(result.Cameras) {
			cameras[i] = result.Cameras[i]
		}
	}
}

func (p *Integration) Inference(project store.ProjectView) *integrations.Inference {
	if !p.Provides(integrations.CapabilityInference) {
		return nil
	}
	var result InferenceResult
	if err := p.client.Call(MethodInference, InferenceParams{Project: ProjectFromView(project)}, &result, callTimeout); err != nil {
		p.client.logf("%v", err)
		return nil
	}
	return result.Inference
}
