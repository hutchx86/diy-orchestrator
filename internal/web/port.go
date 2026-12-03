package web

import (
	"fmt"

	"github.com/hutchx86/diy-orchestrator/internal/store"
)

// cameraView is the per-camera row on a diy-port project page.
type cameraView struct {
	ID          string
	Name        string
	Health      string
	HealthLabel string
	HealthClass string
	FPS         string
	Inference   string
	Stream      string
	IP          string
	Offline     string
}

func cameraViews(project store.ProjectView) []cameraView {
	if project.Report == nil {
		return nil
	}
	out := make([]cameraView, 0)
	for _, entity := range project.Report.Entities {
		if entity.Kind != "camera" {
			continue
		}
		v := cameraView{
			ID:          entity.ID,
			Name:        entity.Name,
			Health:      entity.Health,
			HealthLabel: healthLabel(entity.Health),
			HealthClass: healthClass(entity.Health),
		}
		if v.Name == "" {
			v.Name = entity.ID
		}
		for _, m := range entity.Metrics {
			switch m.Key {
			case "fps":
				v.FPS = formatMetric(m)
			case "inference_ms":
				v.Inference = formatMetric(m) + " ms"
			}
		}
		for _, st := range entity.States {
			switch st.Key {
			case "stream":
				v.Stream = fmt.Sprint(st.Value)
			case "ip":
				v.IP = fmt.Sprint(st.Value)
			case "offline":
				v.Offline = fmt.Sprint(st.Value)
			}
		}
		out = append(out, v)
	}
	return out
}

// camerasConnected counts cameras that are neither failed nor reported
// offline, so the page can say "1 of 2 connected" without a separate metric.
func camerasConnected(cams []cameraView) int {
	n := 0
	for _, c := range cams {
		if c.Health != "error" && c.Offline == "" {
			n++
		}
	}
	return n
}
