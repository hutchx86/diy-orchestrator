package web

import (
	"fmt"
	"strings"

	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

// cameraView is the per-camera row on a diy-port project page.
type cameraView struct {
	ID          string
	Name        string
	MAC         string
	Health      string
	HealthLabel string
	HealthClass string
	FPS         string
	Inference   string
	Detections  string
	Plates      string
	Faces       string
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
			MAC:         formatMAC(entity.ID),
			Health:      entity.Health,
			HealthLabel: healthLabel(entity.Health),
			HealthClass: healthClass(entity.Health),
		}
		// The reporter currently sends the MAC as both id and name. Do not print
		// it twice: use a short label until the agent reports a real name.
		if v.Name == "" || strings.EqualFold(v.Name, entity.ID) {
			if v.MAC == "" {
				v.Name = entity.ID
			} else {
				v.Name = "Camera " + entity.ID[len(entity.ID)-4:]
			}
		}
		detections := 0
		hasDetections := false
		for _, m := range entity.Metrics {
			switch m.Key {
			case "fps":
				v.FPS = formatMetric(m)
			case "inference_ms":
				v.Inference = formatMetric(m) + " ms"
			case "detections.person", "detections.vehicle", "detections.animal",
				"detections.face", "detections.license_plate":
				if n, ok := info.Number(m.Value); ok {
					detections += int(n)
					hasDetections = true
				}
			case "plates.read":
				v.Plates = formatMetric(m)
			case "faces.matched":
				v.Faces = formatMetric(m)
			}
		}
		if hasDetections {
			v.Detections = fmt.Sprintf("%d", detections)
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

// formatMAC renders a 12-hex-digit device ID as AA:BB:CC:DD:EE:FF. Anything
// else (a demo slug, an ONVIF UUID) is left to the caller's ID fallback.
func formatMAC(id string) string {
	if len(id) != 12 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < 12; i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		for _, r := range id[i : i+2] {
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return ""
			}
			b.WriteRune(r)
		}
	}
	return strings.ToUpper(b.String())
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
