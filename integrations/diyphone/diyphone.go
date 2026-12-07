// Package diyphone owns the diy-phone catalog entry. The project has no
// orchestrator control actions or installer yet.
package diyphone

import (
	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
)

// Integration implements integrations.Integration.
type Integration struct{}

// New returns the diy-phone integration.
func New() integrations.Integration { return Integration{} }

func (Integration) Metadata() integrations.Metadata {
	return integrations.Metadata{
		Kind: "diy-phone", Category: "communication", Path: "diy-phone", Name: "diy-phone", Mark: "PH", Class: "k-phone",
		Summary:      "UniFi Talk phone emulator with SIP and handset provisioning.",
		Requirements: "See the project's setup guide.",
		GuideURL:     "https://github.com/hutchx86/diy-phone",
		Order:        50,
		GroupOrder:   50,
	}
}

func (Integration) Install() integrations.Install { return integrations.Install{} }

func (Integration) GroupSummary(group string) string {
	return integrations.DefaultGroupSummary(group)
}

func (Integration) PrimaryMetric() string { return "" }

func (Integration) NavNodes() []string { return []string{"deployments"} }

func (Integration) Actions() []control.Action { return nil }
