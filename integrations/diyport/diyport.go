// Package diyport owns the diy-port integration: its deployment metadata,
// control actions, installer and deployment-page views.
package diyport

import (
	_ "embed"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
)

//go:embed install.sh
var installScript []byte

// Integration implements integrations.Integration.
type Integration struct{}

// New returns the diy-port integration.
func New() integrations.Integration { return Integration{} }

func (Integration) Metadata() integrations.Metadata {
	return integrations.Metadata{
		Kind: "diy-port", Category: "ai", Path: "diy-port", Name: "diy-port", Mark: "AP", Class: "k-port",
		Summary:      "AI Port emulator: pairs cameras, relays streams and runs local object detection.",
		Requirements: "Root on the target host, a Protect console address, and a supported SBC or PC.",
		GuideURL:     "https://github.com/hutchx86/diy-port#quick-start",
		Quick:        true,
		Order:        10,
		GroupOrder:   30,
	}
}

func (Integration) Install() integrations.Install {
	return integrations.Install{
		ScriptName: "diy-port.sh",
		Script:     installScript,
		Console:    integrations.ConsoleRequired,
		Parent:     true,
		Accel:      true,
		Quick:      true,
		Host: integrations.HostInstall{
			Installer:   "/install/diy-port.sh",
			UnitPattern: "aiport-instance-%s.service",
			SourceDir:   "/opt/diy-port",
		},
	}
}

func (Integration) GroupSummary(group string) string {
	return integrations.DefaultGroupSummary(group)
}

func (Integration) PrimaryMetric() string { return "npu.percent" }

func (Integration) NavNodes() []string { return []string{"deployments"} }

func (Integration) Actions() []control.Action {
	return []control.Action{
		{
			Name:        "instance.create",
			Group:       "Instances",
			Label:       "Create instance",
			Description: "Create a new emulated AI Port instance on this host.",
			Fields: []control.Field{
				{Name: "name", Label: "Instance name", Type: "text", Required: true},
				{Name: "iface", Label: "Interface", Type: "text", Help: "Optional; the agent uses its default."},
				{Name: "mac", Label: "MAC address", Type: "text", Help: "Optional."},
			},
		},
		{
			Name:        "instance.restart",
			Group:       "Instances",
			Label:       "Restart instance",
			Description: "Restart one instance's process group.",
			Fields:      []control.Field{{Name: "name", Label: "Instance name", Type: "text", Required: true}},
		},
		{
			Name:        "instance.model",
			Group:       "Instances",
			Label:       "Set advertised model",
			Description: "Choose how the device identifies to Protect: AI Port or AI Port X. The device name is managed by Protect and is not changed.",
			Fields: []control.Field{
				{Name: "name", Label: "Instance name", Type: "text", Required: true},
				{Name: "model", Label: "Advertised model", Type: "select", Required: true, Options: []string{"AI Port", "AI Port X"}},
			},
		},
		{
			Name:        "instance.destroy",
			Group:       "Instances",
			Label:       "Destroy instance",
			Description: "Stop and remove one instance. The state directory is left in place.",
			Destructive: true,
			Fields: []control.Field{
				{Name: "name", Label: "Instance name", Type: "text", Required: true},
				{Name: "confirm_name", Label: "Type the instance name", Type: "text", Required: true},
			},
		},
		{
			Name:        "instance.list",
			Group:       "Instances",
			Label:       "List instances",
			Description: "Return the instance registry from this host.",
		},
		{
			Name:        "settings.get",
			Group:       "Settings",
			Label:       "Read device settings",
			Description: "Return the editable settings catalog and current values for this instance.",
		},
		{
			Name:        "settings.set",
			Group:       "Settings",
			Label:       "Apply device settings",
			Description: "Validate and write settings to this instance's env file. Use the Device settings page for the rendered form.",
			Fields: []control.Field{
				{Name: "values", Label: "Settings JSON", Type: "secret", Required: true, Help: "JSON object of setting key to value. Only changed keys need to be present."},
				{Name: "restart", Label: "Restart after saving", Type: "bool", Help: "Restart the instance unit so the new values take effect."},
			},
		},
		{
			Name:        "settings.restart",
			Group:       "Settings",
			Label:       "Restart the instance",
			Description: "Restart this instance's unit so saved settings take effect.",
		},
		{
			Name:        "settings.set_interval",
			Group:       "Settings",
			Label:       "Set report interval",
			Description: "Change how often this deployment posts a report to the orchestrator.",
			Fields: []control.Field{{
				Name: "seconds", Label: "Interval (seconds)", Type: "number", Required: true,
				Help: "1 to 86400. The reporter applies it on its next cycle.",
			}},
		},
		{
			Name:        "orchestrator.retry",
			Group:       "Status",
			Label:       "Retry now",
			Description: "Queue a wake-up for the agent's next control poll. It reports immediately after, instead of waiting out its backoff.",
		},
	}
}
