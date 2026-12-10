// Package plugin runs an integration as a separate process. The core and the
// process speak newline-delimited JSON-RPC over stdin and stdout. The protocol
// is deliberately small and language-neutral, so a Python or Go adapter can
// implement it without importing this package.
package plugin

import (
	"encoding/json"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

// Contract is the wire contract version. A plugin must report it in describe.
const Contract = "diy.orchestrator.integration.plugin/v1"

// RPC methods.
const (
	MethodDescribe         = "describe"
	MethodEntityMeta       = "entity_meta"
	MethodPanels           = "panels"
	MethodSites            = "sites"
	MethodExposure         = "exposure"
	MethodRoutes           = "routes"
	MethodCameras          = "cameras"
	MethodApplyCameraNames = "apply_camera_names"
	MethodInference        = "inference"
)

// Project is the read-only deployment snapshot sent to a plugin. It carries no
// keys and no history, only what a view provider needs.
type Project struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Kind         string           `json:"kind,omitempty"`
	HostID       string           `json:"host_id,omitempty"`
	LastReportAt *time.Time       `json:"last_report_at,omitempty"`
	Report       *info.DeviceInfo `json:"report,omitempty"`
	LastOutage   *info.Outage     `json:"last_outage,omitempty"`
}

// ProjectFromView builds the plugin-facing project.
func ProjectFromView(v store.ProjectView) Project {
	return Project{
		ID:           v.ID,
		Name:         v.Name,
		Kind:         v.Kind,
		HostID:       v.HostID,
		LastReportAt: v.LastReportAt,
		Report:       v.Report,
		LastOutage:   v.LastOutage,
	}
}

// View converts a plugin-facing project back to the store shape, so an
// adapter can reuse existing view code.
func (p Project) View() store.ProjectView {
	return store.ProjectView{
		ID:           p.ID,
		Name:         p.Name,
		Kind:         p.Kind,
		HostID:       p.HostID,
		LastReportAt: p.LastReportAt,
		Report:       p.Report,
		LastOutage:   p.LastOutage,
	}
}

// DescribeResult is the handshake. Providers lists the optional capabilities
// the process implements; it must cover the manifest's declared list.
type DescribeResult struct {
	Contract  string   `json:"contract"`
	Providers []string `json:"providers"`
}

type EntityMetaParams struct {
	Project Project `json:"project"`
}

type EntityMetaResult struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

type PanelsParams struct {
	Project Project `json:"project"`
}

type PanelsResult struct {
	Panels []integrations.Panel `json:"panels"`
}

type SitesParams struct {
	Project Project `json:"project"`
}

type SitesResult struct {
	Sites []integrations.Site `json:"sites"`
}

type ExposureParams struct {
	Project Project           `json:"project"`
	Site    integrations.Site `json:"site"`
}

type ExposureResult struct {
	View integrations.ExposureView `json:"view"`
}

type RoutesParams struct {
	Project Project           `json:"project"`
	Site    integrations.Site `json:"site"`
}

type RoutesResult struct {
	Routes []integrations.RouteView `json:"routes"`
}

type CamerasParams struct {
	Project Project `json:"project"`
}

type CamerasResult struct {
	Cameras []integrations.Camera `json:"cameras"`
}

type ApplyCameraNamesParams struct {
	Cameras []integrations.Camera `json:"cameras"`
	Names   map[string]string     `json:"names"`
}

type InferenceParams struct {
	Project Project `json:"project"`
}

type InferenceResult struct {
	Inference *integrations.Inference `json:"inference,omitempty"`
}

type request struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type response struct {
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RemoteError    `json:"error,omitempty"`
}

// RemoteError is a plugin-side error.
type RemoteError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RemoteError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}
