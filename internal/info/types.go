// Package info defines the uniform read-only device payload shared by every
// integrated diy-* daemon and consumed by the orchestrator.
package info

import (
	"encoding/json"
	"fmt"
	"time"
)

// SchemaV1 is the wire schema identifier. A breaking change gets a new value.
const SchemaV1 = "diy.info/v1"

var validHealth = map[string]bool{
	"ok": true, "degraded": true, "error": true, "unknown": true,
}

var validSeverity = map[string]bool{
	"ok": true, "warn": true, "error": true, "info": true,
}

var validUnits = map[string]bool{
	"percent": true, "bytes": true, "bytes_per_second": true,
	"seconds": true, "celsius": true, "count": true, "hertz": true,
	"ratio": true, "text": true,
}

// DeviceInfo is one instance of one daemon.
type DeviceInfo struct {
	Schema      string            `json:"schema"`
	CollectedAt time.Time         `json:"collected_at"`
	Kind        string            `json:"kind"`
	Instance    Instance          `json:"instance"`
	Metrics     []Metric          `json:"metrics"`
	States      []State           `json:"states"`
	Entities    []Entity          `json:"entities"`
	Links       map[string]string `json:"links,omitempty"`

	// Capabilities lists the control actions the agent can execute. It is
	// optional so a monitoring-only agent remains valid.
	Capabilities []string `json:"capabilities,omitempty"`

	// Outage is present on the first report after an agent could not reach
	// the orchestrator. It is a transport event, not a device state.
	Outage *Outage `json:"outage,omitempty"`
}

// Outage describes a period between the agent's first failed report and the
// first success after it. Start and end are UTC.
type Outage struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Failures  int       `json:"failures"`
	LastError string    `json:"last_error,omitempty"`
	Restarted bool      `json:"restarted,omitempty"`
}

// Instance identifies the daemon instance and its coarse health.
type Instance struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Model         string `json:"model,omitempty"`
	Version       string `json:"version,omitempty"`
	Address       string `json:"address,omitempty"`
	UptimeSeconds int64  `json:"uptime_seconds,omitempty"`
	Health        string `json:"health"`
	Adopted       *bool  `json:"adopted,omitempty"`
}

// Metric is one named reading. Value is a number, string or bool.
type Metric struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Unit  string `json:"unit"`
	Value any    `json:"value"`
}

// State is one named fact with a severity, rendered as a pill.
type State struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Value    any    `json:"value"`
	Severity string `json:"severity"`
}

// Entity is a sub-device or work unit with the same metric/state shape.
type Entity struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Health  string   `json:"health"`
	Metrics []Metric `json:"metrics"`
	States  []State  `json:"states"`
}

// Validate rejects a payload that cannot be rendered uniformly.
func (d *DeviceInfo) Validate() error {
	if d.Schema != SchemaV1 {
		return fmt.Errorf("schema: got %q, want %q", d.Schema, SchemaV1)
	}
	if d.Kind == "" {
		return fmt.Errorf("kind is empty")
	}
	if d.Instance.ID == "" {
		return fmt.Errorf("instance.id is empty")
	}
	if !validHealth[d.Instance.Health] {
		return fmt.Errorf("instance.health: invalid %q", d.Instance.Health)
	}
	return validateBody(d.Metrics, d.States, d.Entities)
}

func validateBody(metrics []Metric, states []State, entities []Entity) error {
	for i, m := range metrics {
		if m.Key == "" {
			return fmt.Errorf("metrics[%d].key is empty", i)
		}
		if !validUnits[m.Unit] {
			return fmt.Errorf("metrics[%d].unit: invalid %q", i, m.Unit)
		}
	}
	for i, s := range states {
		if s.Key == "" {
			return fmt.Errorf("states[%d].key is empty", i)
		}
		if !validSeverity[s.Severity] {
			return fmt.Errorf("states[%d].severity: invalid %q", i, s.Severity)
		}
	}
	for i, e := range entities {
		if e.ID == "" {
			return fmt.Errorf("entities[%d].id is empty", i)
		}
		if !validHealth[e.Health] {
			return fmt.Errorf("entities[%d].health: invalid %q", i, e.Health)
		}
		if err := validateBody(e.Metrics, e.States, nil); err != nil {
			return fmt.Errorf("entities[%d]: %w", i, err)
		}
	}
	return nil
}

// Number extracts a numeric value from a decoded JSON scalar.
func Number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}
