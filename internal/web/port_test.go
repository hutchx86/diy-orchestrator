package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestCameraViewsMACAndName(t *testing.T) {
	report := &info.DeviceInfo{Entities: []info.Entity{
		{ID: "020000000001", Kind: "camera", Name: "020000000001", Health: "ok"}, // leak-allow: documentation MAC
		{ID: "020000000002", Kind: "camera", Name: "Driveway", Health: "ok"},     // leak-allow: documentation MAC
		{ID: "front-door", Kind: "camera", Name: "front-door", Health: "ok"},
	}}
	cams := cameraViews(store.ProjectView{Report: report})
	if len(cams) != 3 {
		t.Fatalf("cameras = %d, want 3", len(cams))
	}
	if cams[0].Name != "Camera 0001" || cams[0].MAC != "02:00:00:00:00:01" { // leak-allow: documentation MAC
		t.Errorf("mac-only camera = %+v", cams[0])
	}
	if cams[1].Name != "Driveway" || cams[1].MAC != "02:00:00:00:00:02" { // leak-allow: documentation MAC
		t.Errorf("named camera = %+v", cams[1])
	}
	if cams[2].Name != "front-door" || cams[2].MAC != "" {
		t.Errorf("non-mac camera = %+v", cams[2])
	}
}

func TestPortProjectShowsCamerasAndInstanceAction(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	project, _ := project(t, st, "garage-port", "diy-port")

	d := info.DeviceInfo{
		Schema: info.SchemaV1, Kind: "diy-port", CollectedAt: now,
		Capabilities: []string{"instance.create", "instance.list"},
		Instance:     info.Instance{ID: "garage-port", Name: "garage-port", Health: "degraded"},
		Entities: []info.Entity{
			{
				ID: "front-door", Kind: "camera", Name: "front-door", Health: "ok",
				Metrics: []info.Metric{
					{Key: "fps", Label: "FPS", Unit: "count", Value: 30},
					{Key: "inference_ms", Label: "Inference", Unit: "count", Value: 38},
				},
				States: []info.State{
					{Key: "stream", Label: "Stream", Value: "3840x2160", Severity: "info"},
					{Key: "ip", Label: "IP", Value: "192.0.2.50", Severity: "info"},
				},
			},
			{
				ID: "side-gate", Kind: "camera", Name: "side-gate", Health: "error",
				States: []info.State{
					{Key: "offline", Label: "Offline", Value: "3m", Severity: "error"},
					{Key: "ip", Label: "IP", Value: "192.0.2.51", Severity: "info"},
				},
			},
		},
	}
	if err := st.RecordReport(project.ID, project.Keys[0].ID, d, now); err != nil {
		t.Fatalf("RecordReport: %v", err)
	}

	rr := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/deployments/"+project.ID, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	body := rr.Body.String()
	for _, want := range []string{
		"Cameras", "1 of 2 connected", "front-door", "side-gate", "3840x2160",
		"38 ms", "192.0.2.50", "192.0.2.51", "offline 3m", "Create another instance",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}
