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
			Fields:       []Field{{Name: "project_id", Label: "Deployment ID", Type: "text", Required: true}},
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
