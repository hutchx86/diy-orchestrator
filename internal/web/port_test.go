package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/info"
)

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
				Metrics: []info.Metric{{Key: "fps", Label: "FPS", Unit: "count", Value: 30}},
				States:  []info.State{{Key: "stream", Label: "Stream", Value: "3840x2160", Severity: "info"}},
			},
			{
				ID: "side-gate", Kind: "camera", Name: "side-gate", Health: "error",
				States: []info.State{{Key: "offline", Label: "Offline", Value: "3m", Severity: "error"}},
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
		"Cameras", "front-door", "side-gate", "3840x2160", "offline 3m",
		"Create another instance",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}
