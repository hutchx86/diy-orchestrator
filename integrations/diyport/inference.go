package diyport

import (
	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
	"github.com/hutchx86/diy-orchestrator/internal/uiview"
)

// Inference builds the diy-port inference panel.
func (Integration) Inference(project store.ProjectView) *integrations.Inference {
	if project.Report == nil {
		return nil
	}
	values := make(map[string]info.Metric, len(project.Report.Metrics))
	for _, m := range project.Report.Metrics {
		values[m.Key] = m
	}
	view := &integrations.Inference{Title: "Inference", Sub: "Since daemon start"}
	for _, key := range []string{"detections.total", "plates.read", "faces.matched",
		"cameras.online", "cameras.total"} {
		if m, ok := values[key]; ok {
			label := m.Label
			if label == "" {
				label = key
			}
			view.Metrics = append(view.Metrics, integrations.InferenceMetric{Label: label, Value: uiview.Metric(m)})
		}
	}
	if len(view.Metrics) == 0 {
		return nil
	}
	return view
}
