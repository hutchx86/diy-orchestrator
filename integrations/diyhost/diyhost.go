// Package diyhost owns the host manager: the agent that reports host
// resources and installs integrations on a machine. It is a module, not a
// deployment type, so it is hidden from the deployment catalog.
package diyhost

import (
	_ "embed"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
)

//go:embed install.sh
var installScript []byte

// Integration implements integrations.Integration.
type Integration struct{}

// New returns the host manager integration.
func New() integrations.Integration { return Integration{} }

func (Integration) Metadata() integrations.Metadata {
	return integrations.Metadata{
		Kind: "diy-host", Category: "management", Path: "diy-host", Name: "diy-host", Mark: "DH", Class: "k-host",
		Summary:      "Host agent that reports resources and installs integrations on this machine.",
		Requirements: "Linux or macOS with systemd or launchd.",
		Hidden:       true,
	}
}

func (Integration) Install() integrations.Install {
	return integrations.Install{
		ScriptName: "diy-host.sh",
		Script:     installScript,
		Console:    integrations.ConsoleIgnored,
	}
}

func (Integration) GroupSummary(group string) string {
	return integrations.DefaultGroupSummary(group)
}

func (Integration) PrimaryMetric() string { return "" }

func (Integration) NavNodes() []string { return []string{"hosts"} }

func (Integration) Actions() []control.Action {
	return []control.Action{
		{
			Name:         "host.update",
			Group:        "Host",
			Label:        "Update host agent",
			Description:  "Download the orchestrator's current diy-host binary, verify it and restart the agent.",
			Interruptive: true,
		},
		{
			Name:         "host.deploy",
			Group:        "Host",
			Label:        "Deploy integration",
			Description:  "Install and enroll an integration on this host.",
			Interruptive: true,
			LongRunning:  true,
			Fields: []control.Field{
				{Name: "project_id", Label: "Deployment ID", Type: "text", Required: true},
				{Name: "project_name", Label: "Deployment name", Type: "text", Required: true},
				{Name: "kind", Label: "Integration", Type: "select", Required: true, OptionsFrom: "integration"},
				{Name: "token", Label: "Enrollment token", Type: "secret", Required: true},
				{Name: "console", Label: "Protect console", Type: "text", Help: "Console IP or hostname, optionally with a port."},
				{Name: "instance_name", Label: "Instance name", Type: "text", Help: "1 to 12 letters, digits, '-' or '_'."},
				{Name: "parent_iface", Label: "Parent interface", Type: "text"},
				{Name: "accel", Label: "Detector backend", Type: "select", Options: []string{"auto", "rknn", "edgetpu", "openvino", "cpu", "none"}},
				{Name: "force", Label: "Reinstall even if already deployed", Type: "bool"},
			},
		},
		{
			Name:         "host.undeploy",
			Group:        "Host",
			Label:        "Uninstall deployment",
			Description:  "Stop and remove a deployment that this host installed.",
			Interruptive: true,
			Fields:       []control.Field{{Name: "project_id", Label: "Deployment ID", Type: "text", Required: true}},
		},
		{
			Name:        "orchestrator.retry",
			Group:       "Status",
			Label:       "Retry now",
			Description: "Queue a wake-up for the host agent's next control poll. It reports immediately after, instead of waiting out its backoff.",
		},
	}
}
