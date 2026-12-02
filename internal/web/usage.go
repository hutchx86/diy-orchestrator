package web

import (
	"fmt"

	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type usageView struct {
	Label     string
	Class     string
	Current   string
	Available bool
	Line      string
	Area      string
}

func (s *Server) buildUsage(project store.ProjectView) []usageView {
	latest := latestMetrics(project)
	cpu := keySeries(project.History, "cpu.percent")
	ram := ratioSeries(project.History, "mem.percent", "mem.used_bytes", "mem.total_bytes")
	disk := diskSeries(project.History)

	return []usageView{
		makeUsage("CPU", "cpu", cpu, func() (float64, bool) {
			v, ok := latest["cpu.percent"]
			return v, ok
		}),
		makeUsage("RAM", "ram", ram, func() (float64, bool) {
			return percentOf(latest, "mem.percent", "mem.used_bytes", "mem.total_bytes")
		}),
		makeUsage("DISK", "disk", disk, func() (float64, bool) {
			if v, ok := percentOf(latest, "disk.percent", "disk.used_bytes", "disk.total_bytes"); ok {
				return v, ok
			}
			return percentOf(latest, "storage.percent", "storage.used_bytes", "storage.total_bytes")
		}),
	}
}

func makeUsage(label, class string, points []float64, current func() (float64, bool)) usageView {
	v := usageView{Label: label, Class: class, Available: len(points) > 0}
	if value, ok := current(); ok {
		v.Current = fmt.Sprintf("%.0f%%", value)
	} else {
		v.Current = "n/a"
	}
	v.Line, v.Area = spark(points)
	return v
}

func latestMetrics(project store.ProjectView) map[string]float64 {
	out := make(map[string]float64)
	if project.Report == nil {
		return out
	}
	for _, metric := range project.Report.Metrics {
		if v, ok := info.Number(metric.Value); ok {
			out[metric.Key] = v
		}
	}
	return out
}

func keySeries(history []map[string]float64, key string) []float64 {
	out := make([]float64, 0, len(history))
	for _, sample := range history {
		if v, ok := sample[key]; ok {
			out = append(out, v)
		}
	}
	return out
}

func ratioSeries(history []map[string]float64, direct, used, total string) []float64 {
	out := make([]float64, 0, len(history))
	for _, sample := range history {
		if v, ok := sample[direct]; ok {
			out = append(out, v)
			continue
		}
		if u, okU := sample[used]; okU {
			if t, okT := sample[total]; okT && t > 0 {
				out = append(out, u/t*100)
			}
		}
	}
	return out
}

func diskSeries(history []map[string]float64) []float64 {
	if out := ratioSeries(history, "disk.percent", "disk.used_bytes", "disk.total_bytes"); len(out) > 0 {
		return out
	}
	return ratioSeries(history, "storage.percent", "storage.used_bytes", "storage.total_bytes")
}

func percentOf(m map[string]float64, direct, used, total string) (float64, bool) {
	if v, ok := m[direct]; ok {
		return v, true
	}
	u, okU := m[used]
	t, okT := m[total]
	if okU && okT && t > 0 {
		return u / t * 100, true
	}
	return 0, false
}
