package web

import (
	"fmt"
	"time"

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
	Gaps      []sparkGap
	GapLabel  string
}

func (s *Server) buildUsage(project store.ProjectView) []usageView {
	latest := latestMetrics(project)
	cpu := keySeries(project.History, project.HistoryTimes, "cpu.percent")
	ram := ratioSeries(project.History, project.HistoryTimes, "mem.percent", "mem.used_bytes", "mem.total_bytes")
	if len(ram) == 0 {
		ram = ratioSeries(project.History, project.HistoryTimes, "mem.percent", "mem.used.bytes", "mem.total.bytes")
	}
	disk := diskSeries(project.History, project.HistoryTimes)

	return []usageView{
		makeUsage("CPU", "cpu", cpu, project.LastOutage, func() (float64, bool) {
			v, ok := latest["cpu.percent"]
			return v, ok
		}),
		makeUsage("RAM", "ram", ram, project.LastOutage, func() (float64, bool) {
			if v, ok := percentOf(latest, "mem.percent", "mem.used_bytes", "mem.total_bytes"); ok {
				return v, true
			}
			return percentOf(latest, "mem.percent", "mem.used.bytes", "mem.total.bytes")
		}),
		makeUsage("DISK", "disk", disk, project.LastOutage, func() (float64, bool) {
			if v, ok := percentOf(latest, "disk.percent", "disk.used_bytes", "disk.total_bytes"); ok {
				return v, true
			}
			if v, ok := percentOf(latest, "disk.percent", "disk.used.bytes", "disk.total.bytes"); ok {
				return v, true
			}
			return percentOf(latest, "storage.percent", "storage.used_bytes", "storage.total_bytes")
		}),
	}
}

func makeUsage(label, class string, points []seriesPoint, outage *info.Outage, current func() (float64, bool)) usageView {
	v := usageView{Label: label, Class: class, Available: len(points) > 0}
	if value, ok := current(); ok {
		v.Current = fmt.Sprintf("%.0f%%", value)
	} else {
		v.Current = "n/a"
	}
	v.Line, v.Area, v.Gaps, v.GapLabel = spark(points, outage)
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

func keySeries(history []map[string]float64, times []time.Time, key string) []seriesPoint {
	out := make([]seriesPoint, 0, len(history))
	for i, sample := range history {
		v, ok := sample[key]
		if !ok {
			continue
		}
		var at time.Time
		if i < len(times) {
			at = times[i]
		}
		out = append(out, seriesPoint{At: at, Value: v})
	}
	return out
}

func ratioSeries(history []map[string]float64, times []time.Time, direct, used, total string) []seriesPoint {
	out := make([]seriesPoint, 0, len(history))
	for i, sample := range history {
		var value float64
		if v, ok := sample[direct]; ok {
			value = v
		} else if u, okU := sample[used]; okU {
			if t, okT := sample[total]; okT && t > 0 {
				value = u / t * 100
			} else {
				continue
			}
		} else {
			continue
		}
		var at time.Time
		if i < len(times) {
			at = times[i]
		}
		out = append(out, seriesPoint{At: at, Value: value})
	}
	return out
}

func diskSeries(history []map[string]float64, times []time.Time) []seriesPoint {
	if out := ratioSeries(history, times, "disk.percent", "disk.used_bytes", "disk.total_bytes"); len(out) > 0 {
		return out
	}
	if out := ratioSeries(history, times, "disk.percent", "disk.used.bytes", "disk.total.bytes"); len(out) > 0 {
		return out
	}
	return ratioSeries(history, times, "storage.percent", "storage.used_bytes", "storage.total_bytes")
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
