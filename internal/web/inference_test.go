package web

import (
	"testing"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestBuildInferencePortAndKey(t *testing.T) {
	s := &Server{integrations: builtin.MustNew()}
	port := store.ProjectView{
		Kind: "diy-port",
		Report: &info.DeviceInfo{Metrics: []info.Metric{
			{Key: "detections.total", Label: "Detections (since start)", Unit: "count", Value: 12},
			{Key: "plates.read", Label: "License plates read", Unit: "count", Value: 3},
			{Key: "faces.matched", Label: "Faces matched", Unit: "count", Value: 2},
		}},
	}
	view := s.buildInference(port)
	if view == nil || view.Title != "Inference" || len(view.Metrics) != 3 {
		t.Fatalf("port inference = %+v", view)
	}
	key := store.ProjectView{
		Kind: "diy-key",
		Report: &info.DeviceInfo{Metrics: []info.Metric{
			{Key: "tasks.completed", Label: "Tasks completed (since start)", Unit: "count", Value: 10},
			{Key: "tasks.face.completed", Label: "Face tasks completed", Unit: "count", Value: 4},
			{Key: "tasks.face.failed", Label: "Face tasks failed", Unit: "count", Value: 1},
		}},
	}
	view = s.buildInference(key)
	if view == nil || view.Title != "AI workload" || len(view.Metrics) != 3 {
		t.Fatalf("key inference = %+v", view)
	}
}
