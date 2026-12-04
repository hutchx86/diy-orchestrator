package web

import (
	"sort"
	"strings"

	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type inferenceMetric struct {
	Label string
	Value string
}

type inferenceView struct {
	Title   string
	Sub     string
	Metrics []inferenceMetric
}

// buildInference is the integration-owned inference panel. It only exposes
// counters the agent actually reports; a missing metric stays absent rather
// than showing a fabricated zero.
func (s *Server) buildInference(project store.ProjectView) *inferenceView {
	kind := projectKind(project)
	if project.Report == nil || (kind != "diy-port" && kind != "diy-key") {
		return nil
	}
	values := make(map[string]info.Metric, len(project.Report.Metrics))
	for _, m := range project.Report.Metrics {
		values[m.Key] = m
	}
	view := &inferenceView{}
	appendMetric := func(key string) {
		m, ok := values[key]
		if !ok {
			return
		}
		label := m.Label
		if label == "" {
			label = key
		}
		view.Metrics = append(view.Metrics, inferenceMetric{Label: label, Value: formatMetric(m)})
	}

	switch kind {
	case "diy-port":
		view.Title = "Inference"
		view.Sub = "Since daemon start"
		for _, key := range []string{"detections.total", "plates.read", "faces.matched",
			"cameras.online", "cameras.total"} {
			appendMetric(key)
		}
	case "diy-key":
		view.Title = "AI workload"
		view.Sub = "Since daemon start"
		for _, key := range []string{"tasks.completed", "tasks.failed", "tasks.dropped",
			"queue.running", "queue.queued"} {
			appendMetric(key)
		}
		groups := make([]string, 0)
		for key := range values {
			if !strings.HasPrefix(key, "tasks.") ||
				(!strings.HasSuffix(key, ".completed") && !strings.HasSuffix(key, ".failed")) {
				continue
			}
			group := strings.TrimPrefix(key, "tasks.")
			if i := strings.IndexByte(group, '.'); i > 0 {
				groups = append(groups, group[:i])
			}
		}
		sort.Strings(groups)
		last := ""
		for _, group := range groups {
			if group == last {
				continue
			}
			last = group
			appendMetric("tasks." + group + ".completed")
			appendMetric("tasks." + group + ".failed")
		}
	}
	if len(view.Metrics) == 0 {
		return nil
	}
	return view
}
