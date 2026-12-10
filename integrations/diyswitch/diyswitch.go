// Package diyswitch owns the diy-switch catalog entry. The project has no
// orchestrator control actions or installer yet.
package diyswitch

import (
	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
)

// Integration implements integrations.Integration.
type Integration struct{}

// New returns the diy-switch integration.
func New() integrations.Integration { return Integration{} }

func (Integration) Metadata() integrations.Metadata {
	return integrations.Metadata{
		Kind: "diy-switch", Category: "network", Path: "diy-switch", Name: "diy-switch", Mark: "SW", Class: "k-switch",
		Summary:      "UniFi switch emulator backed by Open vSwitch.",
		Requirements: "See the project's setup guide.",
		GuideURL:     "https://github.com/hutchx86/diy-switch",
		Order:        30,
		GroupOrder:   40,
	}
}

func (Integration) Install() integrations.Install { return integrations.Install{} }

func (Integration) GroupSummary(group string) string {
	return integrations.DefaultGroupSummary(group)
}

func (Integration) PrimaryMetric() string { return "" }

func (Integration) NavNodes() []string { return []string{"deployments"} }

func (Integration) Actions() []control.Action { return nil }
