package diykey

import (
	"sort"
	"strings"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
	"github.com/hutchx86/diy-orchestrator/internal/uiview"
)

// Inference builds the diy-key AI workload panel.
func (Integration) Inference(project store.ProjectView) *integrations.Inference {
	if project.Report == nil {
		return nil
	}
	values := make(map[string]info.Metric, len(project.Report.Metrics))
	for _, m := range project.Report.Metrics {
		values[m.Key] = m
	}
	view := &integrations.Inference{Title: "AI workload", Sub: "Since daemon start"}
	appendMetric := func(key string) {
		if m, ok := values[key]; ok {
			label := m.Label
			if label == "" {
				label = key
			}
			view.Metrics = append(view.Metrics, integrations.InferenceMetric{Label: label, Value: uiview.Metric(m)})
		}
	}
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
	if len(view.Metrics) == 0 {
		return nil
	}
	return view
}
