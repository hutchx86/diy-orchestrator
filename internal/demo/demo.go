// Package demo seeds a store with three synthetic projects for UI work. It is
// only reachable through -mock.
package demo

import (
	"fmt"
	"math"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

const samples = 30

// Seed creates the demo projects and 30 reports each, so sparklines have data.
func Seed(s *store.Store) error {
	now := time.Now().UTC()
	specs := []struct {
		name  string
		kind  string
		build func(float64) info.DeviceInfo
	}{
		{"demo-hub", "diy-sdwan", sdwan},
		{"demo-key", "diy-key", key},
		{"demo-key-2", "diy-key", keyAlt},
		{"demo-port", "diy-port", port},
	}
	for _, spec := range specs {
		project, _, err := s.CreateProject(spec.name, spec.kind, 0)
		if err != nil {
			return fmt.Errorf("demo: create %s: %w", spec.name, err)
		}
		if len(project.Keys) == 0 {
			return fmt.Errorf("demo: %s has no key", spec.name)
		}
		if _, _, err := s.AddKey(project.ID, "control", []string{apikey.ScopeControl}, 0); err != nil {
			return fmt.Errorf("demo: control key %s: %w", spec.name, err)
		}
		keyID := project.Keys[0].ID
		for i := 0; i < samples; i++ {
			d := spec.build(float64(i))
			at := now.Add(-time.Duration(samples-i) * 15 * time.Second)
			d.CollectedAt = at
			if err := s.RecordReport(project.ID, keyID, d, at); err != nil {
				return fmt.Errorf("demo: report %s: %w", spec.name, err)
			}
		}
	}
	return nil
}

func wave(tick, base, amp float64) float64 { return base + amp*math.Sin(tick/3) }

func metric(key, label, unit string, v any) info.Metric {
	return info.Metric{Key: key, Label: label, Unit: unit, Value: v}
}

func state(key, label string, v any, sev string) info.State {
	return info.State{Key: key, Label: label, Value: v, Severity: sev}
}

func entity(id, kind, name, health string, metrics []info.Metric, states []info.State) info.Entity {
	return info.Entity{ID: id, Kind: kind, Name: name, Health: health, Metrics: metrics, States: states}
}

func boolPtr(v bool) *bool { return &v }

func sdwan(tick float64) info.DeviceInfo {
	return info.DeviceInfo{
		Schema: info.SchemaV1,
		Kind:   "diy-sdwan",
		Capabilities: []string{
			"site.create", "site.update", "site.delete", "site.sync", "site.config",
			"routes.set_enabled", "settings.set_topology", "endpoint.set",
			"cert.pin", "fritzbox.add", "hub.apply",
		},
		Instance: info.Instance{
			ID: "sdwan-hub", Name: "sdwan-hub", Model: "WireGuard hub", Version: "main",
			Address: "203.0.113.10", UptimeSeconds: 41 * 24 * 3600, Health: "ok",
		},
		Metrics: []info.Metric{
			metric("sites.total", "Sites", "count", 3),
			metric("peers.up", "Peers", "count", 3),
			metric("rx.bytes_per_second", "RX", "bytes_per_second", wave(tick, 1.2e6, 3.0e5)),
			metric("tx.bytes_per_second", "TX", "bytes_per_second", wave(tick, 8.4e5, 1.8e5)),
			metric("cpu.percent", "CPU", "percent", wave(tick, 9, 4)),
			metric("mem.used_bytes", "Memory used", "bytes", wave(tick, 1.9e9, 5e7)),
			metric("mem.total_bytes", "Memory total", "bytes", 4.0e9),
			metric("storage.used_bytes", "Storage used", "bytes", wave(tick, 1.1e10, 2e8)),
			metric("storage.total_bytes", "Storage total", "bytes", 3.2e10),
		},
		States: []info.State{
			state("topology", "Topology", "hub-and-spoke", "info"),
			state("last_sync", "Last sync", "12s", "ok"),
			state("endpoint_drift", "Endpoint drift", "1 site", "warn"),
		},
		Entities: []info.Entity{
			entity("site-a", "site", "site-a", "ok", []info.Metric{
				metric("rx.bytes_per_second", "RX", "bytes_per_second", wave(tick, 4.2e5, 6e4)),
				metric("tx.bytes_per_second", "TX", "bytes_per_second", wave(tick, 1.1e5, 2e4)),
				metric("last_handshake", "Handshake", "seconds", 12),
				metric("peers_up", "Peers", "count", 1),
			}, []info.State{state("role", "Role", "spoke", "info"), state("sync", "Sync", "ok", "ok"), state("lan_subnets", "LAN subnets", "192.0.2.0/24", "info"), state("disabled_peers", "Disabled peers", "peer-b", "warn"), state("cert_status", "Certificate", "changed", "error")}),
			entity("peer-b", "site", "peer-b", "ok", []info.Metric{
				metric("rx.bytes_per_second", "RX", "bytes_per_second", wave(tick, 5.1e5, 7e4)),
				metric("tx.bytes_per_second", "TX", "bytes_per_second", wave(tick, 1.7e5, 2.5e4)),
				metric("last_handshake", "Handshake", "seconds", 19),
				metric("peers_up", "Peers", "count", 1),
			}, []info.State{state("role", "Role", "spoke", "info"), state("sync", "Sync", "ok", "ok"), state("lan_subnets", "LAN subnets", "198.51.100.0/24", "info"), state("disabled_peers", "Disabled peers", "", "info"), state("cert_status", "Certificate", "ok", "ok")}),
			entity("old-trafford-udm", "site", "old-trafford-udm", "ok", []info.Metric{
				metric("rx.bytes_per_second", "RX", "bytes_per_second", wave(tick, 2.9e5, 4e4)),
				metric("tx.bytes_per_second", "TX", "bytes_per_second", wave(tick, 0.8e5, 1.5e4)),
				metric("last_handshake", "Handshake", "seconds", 24),
				metric("peers_up", "Peers", "count", 1),
			}, []info.State{state("role", "Role", "spoke", "info"), state("sync", "Sync", "ok", "ok"), state("lan_subnets", "LAN subnets", "203.0.113.0/24", "info"), state("disabled_peers", "Disabled peers", "", "info"), state("cert_status", "Certificate", "ok", "ok")}),
		},
	}
}

func key(tick float64) info.DeviceInfo {
	return info.DeviceInfo{
		Schema:       info.SchemaV1,
		Kind:         "diy-key",
		Capabilities: []string{"host.reboot"},
		Instance: info.Instance{
			ID: "hallway-key", Name: "hallway-key", Model: "UP-AI-KEY", Version: "1.4.2",
			Address: "192.0.2.41", UptimeSeconds: 12 * 24 * 3600, Health: "ok", Adopted: boolPtr(true),
		},
		Metrics: []info.Metric{
			metric("cpu.percent", "CPU", "percent", wave(tick, 12, 3)),
			metric("npu.percent", "NPU", "percent", wave(tick, 31, 6)),
			metric("temp.celsius", "Temp", "celsius", wave(tick, 47.5, 1.2)),
			metric("mem.used_bytes", "Memory used", "bytes", 5.4e8),
			metric("storage.used_bytes", "Storage used", "bytes", 1.2e10),
		},
		States: []info.State{
			state("adopted", "Adopted", true, "ok"),
			state("console", "Console", "console.example", "ok"),
			state("firmware", "Firmware", "1.4.2", "info"),
		},
		Entities: []info.Entity{
			entity("queue.second_verifier", "queue", "Second verifier", "ok", []info.Metric{
				metric("queued", "Queued", "count", 0),
				metric("running", "Running", "count", 1),
				metric("dropped", "Dropped", "count", 0),
			}, nil),
			entity("model.second_verifier", "model", "second_verifier_mlabel", "ok", []info.Metric{
				metric("inference_ms", "Inference", "count", wave(tick, 18, 4)),
			}, nil),
		},
	}
}

// keyAlt is a second diy-key with its own identity and a phase-shifted wave,
// so two deployments of one kind render with different curves.
func keyAlt(tick float64) info.DeviceInfo {
	d := key(tick + 5)
	d.Instance.ID = "upstairs-key"
	d.Instance.Name = "upstairs-key"
	d.Instance.Address = "192.0.2.43"
	d.Instance.UptimeSeconds = 3 * 24 * 3600
	return d
}

func port(tick float64) info.DeviceInfo {
	return info.DeviceInfo{
		Schema: info.SchemaV1,
		Kind:   "diy-port",
		Capabilities: []string{
			"instance.create", "instance.restart", "instance.rename",
			"instance.destroy", "instance.list",
		},
		Instance: info.Instance{
			ID: "garage-port", Name: "garage-port", Model: "UVC AI Port", Version: "4.2.1",
			Address: "192.0.2.42", UptimeSeconds: 6 * 24 * 3600, Health: "degraded", Adopted: boolPtr(true),
		},
		Metrics: []info.Metric{
			metric("cameras.online", "Cams", "count", 1),
			metric("npu.percent", "NPU", "percent", wave(tick, 62, 8)),
			metric("inference.ms", "Infer", "count", wave(tick, 38, 6)),
			metric("cpu.percent", "CPU", "percent", wave(tick, 34, 5)),
			metric("temp.celsius", "Temp", "celsius", wave(tick, 61.2, 1.5)),
			metric("mem.used_bytes", "Memory used", "bytes", wave(tick, 7.4e8, 4e7)),
			metric("mem.total_bytes", "Memory total", "bytes", 1.6e9),
			metric("storage.used_bytes", "Storage used", "bytes", wave(tick, 2.1e10, 2e8)),
			metric("storage.total_bytes", "Storage total", "bytes", 6.4e10),
		},
		States: []info.State{
			state("adopted", "Adopted", true, "ok"),
			state("console", "Console", "console.example", "ok"),
			state("firmware", "Firmware", "4.2.1", "info"),
		},
		Entities: []info.Entity{
			entity("front-door", "camera", "front-door", "ok", []info.Metric{
				metric("fps", "FPS", "count", 30),
				metric("inference_ms", "Inference", "count", 38),
			}, []info.State{state("stream", "Stream", "3840x2160", "info"), state("ip", "IP", "192.0.2.50", "info")}),
			entity("side-gate", "camera", "side-gate", "error", []info.Metric{
				metric("fps", "FPS", "count", 0),
			}, []info.State{state("offline", "Offline", "3m", "error"), state("ip", "IP", "192.0.2.51", "info")}),
			entity("inference", "queue", "inference", "ok", []info.Metric{
				metric("running", "Running", "count", 1),
				metric("queued", "Queued", "count", 0),
			}, nil),
		},
	}
}
