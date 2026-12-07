// Package diysdwan owns the diy-sdwan integration: its deployment metadata,
// control actions, installer and site views.
package diysdwan

import (
	_ "embed"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
)

//go:embed install.sh
var installScript []byte

// Integration implements integrations.Integration and integrations.SiteProvider.
type Integration struct{}

// New returns the diy-sdwan integration.
func New() integrations.Integration { return Integration{} }

func (Integration) Metadata() integrations.Metadata {
	return integrations.Metadata{
		Kind: "diy-sdwan", Category: "network", Path: "diy-sdwan", Name: "diy-sdwan", Mark: "SD", Class: "k-sdwan",
		Summary:      "SD-WAN hub and site controller with WireGuard peers.",
		Requirements: "A Linux hub with WireGuard, and one or more site hosts.",
		GuideURL:     "https://github.com/hutchx86/diy-sdwan",
		Order:        40,
		GroupOrder:   10,
	}
}

func (Integration) Install() integrations.Install {
	return integrations.Install{
		ScriptName: "diy-sdwan.sh",
		Script:     installScript,
		Console:    integrations.ConsoleIgnored,
		Host: integrations.HostInstall{
			Installer:      "/install/diy-sdwan.sh",
			UnitPattern:    "sdwand.service",
			SourceDir:      "/opt/sdwan",
			Interface:      "wg0",
			SingleInstance: true,
			Result: map[string]string{
				"web_ui":        "http://127.0.0.1:8080",
				"web_user":      "admin",
				"password_file": "/etc/sdwand/web-password",
				"hub_firewall":  "off",
			},
		},
	}
}

func (Integration) GroupSummary(group string) string {
	if group == "Settings" {
		return "Endpoint, certificate, FRITZ!Box."
	}
	return integrations.DefaultGroupSummary(group)
}

func (Integration) PrimaryMetric() string { return "rx.bytes_per_second" }

func (Integration) NavNodes() []string { return []string{"deployments"} }

func (Integration) Actions() []control.Action {
	return []control.Action{
		{
			Name:          "site.create",
			Group:         "Sites",
			Label:         "Add site to this hub",
			Description:   "Add a UniFi console site to the enrolled diy-sdwan hub's inventory. FRITZ!Box sites are not yet implemented.",
			SecretResults: []string{"config"},
			Fields: []control.Field{
				{Name: "id", Label: "Site ID", Type: "text", Required: true, Help: "Stable slug, for example site-a."},
				{Name: "name", Label: "Name", Type: "text", Required: true},
				{Name: "console_addr", Label: "Console address", Type: "text", Required: true},
				{Name: "api_key", Label: "Console API key", Type: "secret", Required: true, Help: "Integration API key from the console. Held in memory only."},
				{Name: "console_cert_url", Label: "Console certificate URL", Type: "text", Help: "HTTPS URL of a PEM certificate for a self-signed console. Optional."},
				{Name: "unifi_site_id", Label: "UniFi site ID", Type: "text", Help: "Defaults to default."},
				{Name: "role", Label: "Role", Type: "select", Required: true, Options: []string{"spoke", "hub"}},
				{Name: "lan_subnets", Label: "LAN subnets", Type: "list", Help: "One CIDR per line, for example 192.0.2.0/24."},
				{Name: "endpoint", Label: "WireGuard endpoint", Type: "text", Help: "Required for the hub, optional for a spoke."},
				{Name: "listen_port", Label: "Listen port", Type: "number"},
				{Name: "exposure", Label: "Exposure", Type: "select", Options: []string{"open", "restricted"}, Help: "Open reaches every site. Restricted uses the peer list below."},
				{Name: "exposure_peers", Label: "Exposure peers", Type: "list", Help: "Site IDs, one per line. Only for restricted exposure."},
				{Name: "exposure_egress_limited", Label: "Limit egress to listed subnets", Type: "bool", Help: "Unchecked exposes all subnets of the selected peers."},
				{Name: "exposure_ingress_limited", Label: "Limit ingress to listed subnets", Type: "bool", Help: "Unchecked exposes all of this site's subnets."},
				{Name: "exposure_egress_subnets", Label: "Egress subnets", Type: "list", Help: "Peer subnets, one CIDR per line, when egress is limited."},
				{Name: "exposure_ingress_subnets", Label: "Ingress subnets", Type: "list", Help: "This site's subnets, one CIDR per line, when ingress is limited."},
				{Name: "exposure_json", Label: "Advanced exposure JSON", Type: "text", Help: "Full Exposure JSON for per-peer or asymmetric rules. Overrides the exposure fields above."},
			},
		},
		{
			Name:        "site.update",
			Group:       "Sites",
			Label:       "Update site",
			Description: "Change an existing site. Only supplied fields change; role and kind are fixed at creation.",
			Fields: []control.Field{
				{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site"},
				{Name: "name", Label: "Name", Type: "text"},
				{Name: "console_addr", Label: "Console address", Type: "text"},
				{Name: "api_key", Label: "Console API key", Type: "secret", Help: "Leave blank to keep the current key."},
				{Name: "console_cert_url", Label: "Console certificate URL", Type: "text", Help: "HTTPS URL of a PEM certificate for a self-signed console. Blank clears it."},
				{Name: "lan_subnets", Label: "LAN subnets", Type: "list"},
				{Name: "exposure", Label: "Exposure", Type: "select", Options: []string{"unchanged", "open", "restricted"}, Help: "Unchanged leaves the current policy. Open reaches every site."},
				{Name: "exposure_peers", Label: "Exposure peers", Type: "list", Help: "Site IDs, one per line. Only for restricted exposure."},
				{Name: "exposure_egress_limited", Label: "Limit egress to listed subnets", Type: "bool", Help: "Unchecked exposes all subnets of the selected peers."},
				{Name: "exposure_ingress_limited", Label: "Limit ingress to listed subnets", Type: "bool", Help: "Unchecked exposes all of this site's subnets."},
				{Name: "exposure_egress_subnets", Label: "Egress subnets", Type: "list", Help: "Peer subnets, one CIDR per line, when egress is limited."},
				{Name: "exposure_ingress_subnets", Label: "Ingress subnets", Type: "list", Help: "This site's subnets, one CIDR per line, when ingress is limited."},
				{Name: "exposure_json", Label: "Advanced exposure JSON", Type: "text", Help: "Full Exposure JSON for per-peer or asymmetric rules. Overrides the exposure fields above."},
			},
		},
		{
			Name:        "site.delete",
			Group:       "Sites",
			Label:       "Delete site",
			Description: "Remove a site and its generated config.",
			Destructive: true,
			Fields: []control.Field{
				{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site", Help: "Choose from the sites this hub last reported."},
				{Name: "confirm_name", Label: "Type the site name", Type: "text", Required: true, ConfirmSource: "site_id", Help: "Must match the selected site name exactly."},
			},
		},
		{
			Name:        "site.sync",
			Group:       "Sites",
			Label:       "Sync site",
			Description: "Reconcile routes and firewall policy for one site.",
			Fields:      []control.Field{{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site"}},
		},
		{
			Name:          "site.config",
			Group:         "Sites",
			Label:         "Show WireGuard config",
			Description:   "Return the generated client config for one site.",
			SecretResults: []string{"config"},
			Fields:        []control.Field{{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site"}},
		},
		{
			Name:        "routes.set_enabled",
			Group:       "Routing",
			Label:       "Enable or disable routes",
			Description: "Toggle the routes from one site to one peer.",
			Fields: []control.Field{
				{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site"},
				{Name: "peer_id", Label: "Peer", Type: "select", Required: true, OptionsFrom: "site"},
				{Name: "enabled", Label: "Enabled", Type: "bool", Required: true},
			},
		},
		{
			Name:        "endpoint.set",
			Group:       "Settings",
			Label:       "Set endpoint",
			Description: "Set a site's advertised WireGuard endpoint.",
			Fields: []control.Field{
				{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site"},
				{Name: "endpoint", Label: "Endpoint", Type: "text", Required: true},
			},
		},
		{
			Name:        "cert.pin",
			Group:       "Settings",
			Label:       "Pin console certificate",
			Description: "Fetch the console's current certificate and pin its SHA-256 fingerprint.",
			Fields: []control.Field{
				{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site"},
			},
		},
		{
			Name:        "hub.apply",
			Group:       "Advanced",
			Label:       "Apply hub WireGuard config",
			Description: "Regenerate and apply the hub's own wg0 interface.",
			Destructive: true,
		},
		{
			Name:        "orchestrator.retry",
			Group:       "Status",
			Label:       "Retry now",
			Description: "Queue a wake-up for the agent's next control poll. It reports immediately after, instead of waiting out its backoff.",
		},
	}
}
