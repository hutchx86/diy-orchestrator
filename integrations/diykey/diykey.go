// Package diykey owns the diy-key integration: its deployment metadata,
// control actions, installer and deployment-page views.
package diykey

import (
	_ "embed"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

//go:embed install.sh
var installScript []byte

// Integration implements integrations.Integration.
type Integration struct{}

// New returns the diy-key integration.
func New() integrations.Integration { return Integration{} }

func (Integration) Metadata() integrations.Metadata {
	return integrations.Metadata{
		Kind: "diy-key", Category: "ai", Path: "diy-key", Name: "diy-key", Mark: "AK", Class: "k-key",
		Summary:      "AI Key emulator for Protect AI workloads and model queues.",
		Requirements: "See the project's setup guide.",
		GuideURL:     "https://github.com/hutchx86/diy-key",
		Order:        20,
		GroupOrder:   20,
	}
}

func (Integration) Install() integrations.Install {
	return integrations.Install{
		ScriptName: "diy-key.sh",
		Script:     installScript,
		Console:    integrations.ConsoleOptional,
		Parent:     true,
		Host: integrations.HostInstall{
			Installer:   "/install/diy-key.sh",
			UnitPattern: "diy-key-instance-%s.service",
			SourceDir:   "/opt/diy-key",
		},
	}
}

func (Integration) GroupSummary(group string) string {
	if group == "Host" {
		return "Reboot the host."
	}
	return integrations.DefaultGroupSummary(group)
}

func (Integration) PrimaryMetric() string { return "npu.percent" }

func (Integration) NavNodes() []string { return []string{"deployments"} }

func (Integration) EntityMeta(project store.ProjectView) (string, int) {
	if project.Report == nil {
		return "Work items", 0
	}
	return "Work items", len(project.Report.Entities)
}

func (Integration) Actions() []control.Action {
	return []control.Action{
		{
			Name:         "host.reboot",
			Group:        "Host",
			Label:        "Reboot host",
			Description:  "Reboot the host. The project goes stale until it reports again.",
			Interruptive: true,
		},
		{
			Name:        "settings.get",
			Group:       "Settings",
			Label:       "Read device settings",
			Description: "Return the editable settings catalog and current values for this deployment.",
		},
		{
			Name:        "settings.set",
			Group:       "Settings",
			Label:       "Apply device settings",
			Description: "Validate and write settings to this deployment's env file. Use the Device settings page for the rendered form.",
			Fields: []control.Field{
				{Name: "values", Label: "Settings JSON", Type: "secret", Required: true, Help: "JSON object of setting key to value. Only changed keys need to be present."},
				{Name: "restart", Label: "Restart after saving", Type: "bool", Help: "Restart the service so the new values take effect."},
			},
		},
		{
			Name:        "settings.restart",
			Group:       "Settings",
			Label:       "Restart the service",
			Description: "Restart the service so saved settings take effect.",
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
	}
}
