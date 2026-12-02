// Package mock provides synthetic DeviceInfo payloads for local UI work. It is
// never used by a production target list.
package mock

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/config"
	"github.com/hutchx86/diy-orchestrator/internal/info"
)

// Source returns three representative devices with slightly varying numbers so
// sparklines have something to draw.
type Source struct {
	mu   sync.Mutex
	tick int
}

// Fetch implements poll.Source.
func (s *Source) Fetch(_ context.Context, t config.Target) (info.DeviceInfo, error) {
	s.mu.Lock()
	s.tick++
	tick := s.tick
	s.mu.Unlock()

	var wave = func(base, amp float64) float64 {
		return base + amp*math.Sin(float64(tick)/3.0)
	}
	switch t.Kind {
	case "diy-sdwan":
		return sdwan(wave), nil
	case "diy-key":
		return key(wave), nil
	case "diy-port":
		return port(wave), nil
	}
	return info.DeviceInfo{}, errUnknownKind(t.Kind)
}

type unknownKind string

func (e unknownKind) Error() string { return "mock: unknown kind " + string(e) }

func errUnknownKind(k string) error { return unknownKind(k) }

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

func sdwan(wave func(float64, float64) float64) info.DeviceInfo {
	return info.DeviceInfo{
		Schema:      info.SchemaV1,
		CollectedAt: time.Now().UTC(),
		Kind:        "diy-sdwan",
		Instance: info.Instance{
			ID:            "sdwan-hub",
			Name:          "sdwan-hub",
			Model:         "WireGuard hub",
			Version:       "main",
			Address:       "203.0.113.10",
			UptimeSeconds: 41 * 24 * 3600,
			Health:        "ok",
		},
		Metrics: []info.Metric{
			metric("sites.total", "Sites", "count", 3),
			metric("peers.up", "Peers", "count", 3),
			metric("rx.bytes_per_second", "RX", "bytes_per_second", wave(1.2e6, 3.0e5)),
			metric("tx.bytes_per_second", "TX", "bytes_per_second", wave(8.4e5, 1.8e5)),
		},
		States: []info.State{
			state("topology", "Topology", "hub-and-spoke", "info"),
			state("last_sync", "Last sync", "12s", "ok"),
			state("endpoint_drift", "Endpoint drift", "1 site", "warn"),
		},
		Entities: []info.Entity{
			entity("site-a", "site", "site-a", "ok", []info.Metric{
				metric("rx.bytes_per_second", "RX", "bytes_per_second", wave(4.2e5, 6e4)),
				metric("tx.bytes_per_second", "TX", "bytes_per_second", wave(3.1e5, 5e4)),
				metric("last_handshake", "Handshake", "seconds", 12),
			}, []info.State{state("role", "Role", "spoke", "info")}),
			entity("peer-b", "site", "peer-b", "ok", []info.Metric{
				metric("rx.bytes_per_second", "RX", "bytes_per_second", wave(5.1e5, 7e4)),
				metric("tx.bytes_per_second", "TX", "bytes_per_second", wave(3.8e5, 5e4)),
				metric("last_handshake", "Handshake", "seconds", 19),
			}, []info.State{state("role", "Role", "spoke", "info")}),
			entity("old-trafford-udm", "site", "old-trafford-udm", "ok", []info.Metric{
				metric("rx.bytes_per_second", "RX", "bytes_per_second", wave(2.9e5, 4e4)),
				metric("tx.bytes_per_second", "TX", "bytes_per_second", wave(2.2e5, 3e4)),
				metric("last_handshake", "Handshake", "seconds", 24),
			}, []info.State{state("role", "Role", "spoke", "info")}),
		},
	}
}

func key(wave func(float64, float64) float64) info.DeviceInfo {
	return info.DeviceInfo{
		Schema:      info.SchemaV1,
		CollectedAt: time.Now().UTC(),
		Kind:        "diy-key",
		Instance: info.Instance{
			ID:            "hallway-key",
			Name:          "hallway-key",
			Model:         "UP-AI-KEY",
			Version:       "1.4.2",
			Address:       "192.0.2.41",
			UptimeSeconds: 12 * 24 * 3600,
			Health:        "ok",
			Adopted:       boolPtr(true),
		},
		Metrics: []info.Metric{
			metric("cpu.percent", "CPU", "percent", wave(12, 3)),
			metric("npu.percent", "NPU", "percent", wave(31, 6)),
			metric("temp.celsius", "Temp", "celsius", wave(47.5, 1.2)),
			metric("mem.used_bytes", "Memory used", "bytes", 5.4e8),
			metric("mem.total_bytes", "Memory total", "bytes", 4.0e9),
			metric("storage.used_bytes", "Storage used", "bytes", 1.2e10),
			metric("storage.total_bytes", "Storage total", "bytes", 3.2e10),
		},
		States: []info.State{
			state("adopted", "Adopted", true, "ok"),
			state("console", "Console", "console.example", "ok"),
			state("firmware", "Firmware", "1.4.2", "info"),
			state("ai_mode", "AI mode", "second_verifier", "info"),
		},
		Entities: []info.Entity{
			entity("queue.second_verifier", "queue", "Second verifier", "ok", []info.Metric{
				metric("queued", "Queued", "count", wave(0.5, 1.5)),
				metric("running", "Running", "count", 1),
				metric("dropped", "Dropped", "count", 0),
			}, nil),
			entity("model.second_verifier", "model", "second_verifier_mlabel", "ok", []info.Metric{
				metric("inference_ms", "Inference", "count", wave(18, 4)),
			}, nil),
		},
	}
}

func port(wave func(float64, float64) float64) info.DeviceInfo {
	return info.DeviceInfo{
		Schema:      info.SchemaV1,
		CollectedAt: time.Now().UTC(),
		Kind:        "diy-port",
		Instance: info.Instance{
			ID:            "garage-port",
			Name:          "garage-port",
			Model:         "UVC AI Port",
			Version:       "4.2.1",
			Address:       "192.0.2.42",
			UptimeSeconds: 6 * 24 * 3600,
			Health:        "degraded",
			Adopted:       boolPtr(true),
		},
		Metrics: []info.Metric{
			metric("cameras.online", "Cams", "count", 1),
			metric("npu.percent", "NPU", "percent", wave(62, 8)),
			metric("inference.ms", "Infer", "count", wave(38, 6)),
			metric("cpu.percent", "CPU", "percent", wave(34, 5)),
			metric("mem.used_bytes", "Memory used", "bytes", 8.7e8),
			metric("mem.total_bytes", "Memory total", "bytes", 1.6e9),
			metric("coral.percent", "Coral", "percent", wave(41, 6)),
			metric("temp.celsius", "Temperature", "celsius", wave(61.2, 1.5)),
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
			}, []info.State{state("stream", "Stream", "3840x2160", "info")}),
			entity("side-gate", "camera", "side-gate", "error", []info.Metric{
				metric("fps", "FPS", "count", 0),
			}, []info.State{state("offline", "Offline", "3m", "error")}),
			entity("front-door/main", "stream", "front-door/main", "ok", []info.Metric{
				metric("width", "Width", "count", 3840),
				metric("height", "Height", "count", 2160),
				metric("fps", "FPS", "count", 30),
			}, nil),
			entity("inference", "queue", "inference", "ok", []info.Metric{
				metric("running", "Running", "count", 1),
				metric("queued", "Queued", "count", 0),
				metric("dropped", "Dropped", "count", 0),
			}, nil),
		},
	}
}
