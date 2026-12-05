// Package control defines the typed command catalog and the in-memory command
// queue for the push control plane.
package control

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Field is one parameter in an action form.
type Field struct {
	Name          string
	Label         string
	Type          string // text, number, bool, select, list, secret
	Required      bool
	Options       []string
	OptionsFrom   string // entity kind used to populate a dynamic select
	ConfirmSource string // field name that must match this field's text
	Help          string
}

// Action is one typed command an agent may execute.
type Action struct {
	Name        string
	Label       string
	Group       string
	Description string
	Destructive bool
	// Interruptive actions cause a short loss of service but do not delete
	// data or configuration.
	Interruptive bool
	Fields       []Field
	// SecretResults names result keys that are shown once and then redacted:
	// generated configs carry a private key.
	SecretResults []string
	// LongRunning gives the action a longer delivery lease. Installers can run
	// for minutes while they fetch dependencies or build a project.
	LongRunning bool
}

// HostDeployKinds lists the integrations the host agent can install today.
// The host deploy form and the agent validator both use this list.
var HostDeployKinds = []string{"diy-port", "diy-key", "diy-sdwan"}

var catalogs = map[string][]Action{
	"diy-host": {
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
			Fields: []Field{
				{Name: "project_id", Label: "Deployment ID", Type: "text", Required: true},
				{Name: "project_name", Label: "Deployment name", Type: "text", Required: true},
				{Name: "kind", Label: "Integration", Type: "select", Required: true, Options: HostDeployKinds},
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
			Fields:       []Field{{Name: "project_id", Label: "Deployment ID", Type: "text", Required: true}},
		},
	},
	"diy-sdwan": {
		{
			Name:          "site.create",
			Group:         "Sites",
			Label:         "Add site to this hub",
			Description:   "Add a UniFi console site to the enrolled diy-sdwan hub's inventory. FRITZ!Box sites are not yet implemented.",
			SecretResults: []string{"config"},
			Fields: []Field{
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
			Fields: []Field{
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
			Fields: []Field{
				{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site", Help: "Choose from the sites this hub last reported."},
				{Name: "confirm_name", Label: "Type the site name", Type: "text", Required: true, ConfirmSource: "site_id", Help: "Must match the selected site name exactly."},
			},
		},
		{
			Name:        "site.sync",
			Group:       "Sites",
			Label:       "Sync site",
			Description: "Reconcile routes and firewall policy for one site.",
			Fields:      []Field{{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site"}},
		},
		{
			Name:          "site.config",
			Group:         "Sites",
			Label:         "Show WireGuard config",
			Description:   "Return the generated client config for one site.",
			SecretResults: []string{"config"},
			Fields:        []Field{{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site"}},
		},
		{
			Name:        "routes.set_enabled",
			Group:       "Routing",
			Label:       "Enable or disable routes",
			Description: "Toggle the routes from one site to one peer.",
			Fields: []Field{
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
			Fields: []Field{
				{Name: "site_id", Label: "Site", Type: "select", Required: true, OptionsFrom: "site"},
				{Name: "endpoint", Label: "Endpoint", Type: "text", Required: true},
			},
		},
		{
			Name:        "cert.pin",
			Group:       "Settings",
			Label:       "Pin console certificate",
			Description: "Fetch the console's current certificate and pin its SHA-256 fingerprint.",
			Fields: []Field{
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
	},
	"diy-port": {
		{
			Name:        "instance.create",
			Group:       "Instances",
			Label:       "Create instance",
			Description: "Create a new emulated AI Port instance on this host.",
			Fields: []Field{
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
			Fields:      []Field{{Name: "name", Label: "Instance name", Type: "text", Required: true}},
		},
		{
			Name:        "instance.rename",
			Group:       "Instances",
			Label:       "Rename advertised device",
			Description: "Change the advertised device name. Refused while a camera is paired.",
			Fields: []Field{
				{Name: "name", Label: "Instance name", Type: "text", Required: true},
				{Name: "new_name", Label: "New device name", Type: "text", Required: true, Help: "For example AI PORT X."},
			},
		},
		{
			Name:        "instance.destroy",
			Group:       "Instances",
			Label:       "Destroy instance",
			Description: "Stop and remove one instance. The state directory is left in place.",
			Destructive: true,
			Fields: []Field{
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
			Fields: []Field{
				{Name: "values", Label: "Settings JSON", Type: "text", Required: true, Help: "JSON object of setting key to value. Only changed keys need to be present."},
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
			Fields: []Field{{
				Name: "seconds", Label: "Interval (seconds)", Type: "number", Required: true,
				Help: "1 to 86400. The reporter applies it on its next cycle.",
			}},
		},
	},
	"diy-key": {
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
			Fields: []Field{
				{Name: "values", Label: "Settings JSON", Type: "text", Required: true, Help: "JSON object of setting key to value. Only changed keys need to be present."},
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
			Fields: []Field{{
				Name: "seconds", Label: "Interval (seconds)", Type: "number", Required: true,
				Help: "1 to 86400. The reporter applies it on its next cycle.",
			}},
		},
	},
}

// Actions returns the catalog for a kind.
func Actions(kind string) []Action {
	return catalogs[kind]
}

// Find returns one action from a kind's catalog.
func Find(kind, name string) (Action, bool) {
	for _, a := range catalogs[kind] {
		if a.Name == name {
			return a, true
		}
	}
	return Action{}, false
}

// Normalize validates raw parameters against the action and returns a typed
// map. Unknown fields are rejected.
func Normalize(a Action, raw map[string]any) (map[string]any, error) {
	known := make(map[string]Field, len(a.Fields))
	for _, f := range a.Fields {
		known[f.Name] = f
	}
	for name := range raw {
		if _, ok := known[name]; !ok {
			return nil, fmt.Errorf("%w: unknown field %q", ErrInvalidParams, name)
		}
	}
	out := make(map[string]any, len(raw))
	for _, f := range a.Fields {
		v, present := raw[f.Name]
		if !present || v == nil {
			if f.Required {
				return nil, fmt.Errorf("%w: %s is required", ErrInvalidParams, f.Name)
			}
			continue
		}
		nv, err := normalizeField(f, v)
		if err != nil {
			return nil, err
		}
		out[f.Name] = nv
	}
	return out, nil
}

func normalizeField(f Field, v any) (any, error) {
	switch f.Type {
	case "text", "secret":
		s := strings.TrimSpace(fmt.Sprint(v))
		if f.Required && s == "" {
			return nil, fmt.Errorf("%w: %s is required", ErrInvalidParams, f.Name)
		}
		return s, nil
	case "number":
		switch n := v.(type) {
		case float64:
			return n, nil
		case int:
			return float64(n), nil
		case json.Number:
			parsed, err := n.Float64()
			if err != nil {
				return nil, fmt.Errorf("%w: %s is not a number", ErrInvalidParams, f.Name)
			}
			return parsed, nil
		case string:
			parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
			if err != nil {
				return nil, fmt.Errorf("%w: %s is not a number", ErrInvalidParams, f.Name)
			}
			return parsed, nil
		}
		return nil, fmt.Errorf("%w: %s is not a number", ErrInvalidParams, f.Name)
	case "bool":
		switch b := v.(type) {
		case bool:
			return b, nil
		case string:
			switch strings.ToLower(strings.TrimSpace(b)) {
			case "true", "1", "on", "yes":
				return true, nil
			case "false", "0", "off", "no":
				return false, nil
			}
		}
		return nil, fmt.Errorf("%w: %s is not a boolean", ErrInvalidParams, f.Name)
	case "select":
		s := strings.TrimSpace(fmt.Sprint(v))
		if f.OptionsFrom != "" {
			if f.Required && s == "" {
				return nil, fmt.Errorf("%w: %s is required", ErrInvalidParams, f.Name)
			}
			return s, nil
		}
		for _, opt := range f.Options {
			if s == opt {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%w: %s must be one of %s", ErrInvalidParams, f.Name, strings.Join(f.Options, ", "))
	case "list":
		items := toStringSlice(v)
		if f.Required && len(items) == 0 {
			return nil, fmt.Errorf("%w: %s is required", ErrInvalidParams, f.Name)
		}
		return items, nil
	}
	return nil, fmt.Errorf("%w: unsupported field type %q", ErrInvalidParams, f.Type)
}

func toStringSlice(v any) []string {
	switch x := v.(type) {
	case []string:
		return cleanStrings(x)
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			out = append(out, fmt.Sprint(item))
		}
		return cleanStrings(out)
	case string:
		return cleanStrings(strings.FieldsFunc(x, func(r rune) bool {
			return r == ',' || r == '\n' || r == '\r'
		}))
	}
	return nil
}

func cleanStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// SecretFields returns the names of secret parameters.
func SecretFields(a Action) []string {
	out := make([]string, 0)
	for _, f := range a.Fields {
		if f.Type == "secret" {
			out = append(out, f.Name)
		}
	}
	return out
}
