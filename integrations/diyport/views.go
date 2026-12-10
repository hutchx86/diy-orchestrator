package diyport

import (
	"fmt"
	"strings"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/protect"
	"github.com/hutchx86/diy-orchestrator/internal/store"
	"github.com/hutchx86/diy-orchestrator/internal/uiview"
)

// EntityMeta names the camera count on the deployment page.
func (Integration) EntityMeta(project store.ProjectView) (string, int) {
	return "Paired cameras", len(Integration{}.Cameras(project))
}

// Cameras builds the camera grid from the last report.
func (Integration) Cameras(project store.ProjectView) []integrations.Camera {
	if project.Report == nil {
		return nil
	}
	out := make([]integrations.Camera, 0)
	for _, entity := range project.Report.Entities {
		if entity.Kind != "camera" {
			continue
		}
		v := integrations.Camera{
			ID:          entity.ID,
			Name:        entity.Name,
			MAC:         formatMAC(entity.ID),
			Health:      entity.Health,
			HealthLabel: uiview.HealthLabel(entity.Health),
			HealthClass: uiview.HealthClass(entity.Health),
		}
		// The reporter currently sends the MAC as both id and name. Do not
		// print it twice: use a short label until the agent reports a real name.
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
				v.FPS = uiview.Metric(m)
			case "inference_ms":
				v.Inference = uiview.Metric(m) + " ms"
			case "detections.person", "detections.vehicle", "detections.animal",
				"detections.face", "detections.license_plate":
				if n, ok := info.Number(m.Value); ok {
					detections += int(n)
					hasDetections = true
				}
			case "plates.read":
				v.Plates = uiview.Metric(m)
			case "faces.matched":
				v.Faces = uiview.Metric(m)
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

// ApplyCameraNames replaces the short MAC label with the Protect name.
func (Integration) ApplyCameraNames(cameras []integrations.Camera, names map[string]string) {
	if len(names) == 0 {
		return
	}
	for i := range cameras {
		if name, ok := names[protect.NormalizeMAC(cameras[i].ID)]; ok && name != "" {
			cameras[i].Name = name
		}
	}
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
