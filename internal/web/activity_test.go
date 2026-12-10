package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadActivity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	lines := []string{
		`{"event":"report_accepted","project_id":"p1","ts":"2026-12-04T10:00:00Z"}`,
		`{"event":"project_created","project_id":"p1","name":"Project One","kind":"diy-key","ts":"2026-12-04T10:01:00Z"}`,
		`{"event":"command_created","project_id":"p1","action":"host.reboot","requested_by":"admin","command_id":"c1","ts":"2026-12-04T10:02:00Z"}`,
		`{"event":"alert_dismissed","project_id":"p1","title":"Report stale","alert_id":"a1","actor":"admin","ts":"2026-12-04T10:03:00Z"}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readActivity(path, map[string]string{"p1": "Project One"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("activities = %d, want 3 (report_accepted skipped): %+v", len(got), got)
	}
	if got[0].Category != "alerts" || got[0].Summary != "Alert dismissed: Report stale" {
		t.Fatalf("newest activity = %+v", got[0])
	}
	if got[2].Category != "access" || got[2].ProjectName != "Project One" {
		t.Fatalf("oldest activity = %+v", got[2])
	}
}

func TestActivityPageFilters(t *testing.T) {
	now := time.Now().UTC()
	srv, _ := testServer(t, 60, now)
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	lines := []string{
		`{"event":"project_created","project_id":"p1","name":"Project One","kind":"diy-key","ts":"2026-12-04T10:01:00Z"}`,
		`{"event":"command_created","project_id":"p1","action":"host.reboot","requested_by":"admin","command_id":"c1","ts":"2026-12-04T10:02:00Z"}`,
		`{"event":"alert_dismissed","project_id":"p1","title":"Report stale","alert_id":"a1","actor":"admin","ts":"2026-12-04T10:03:00Z"}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.cfg.AuditPath = path

	rr := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/activity", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	for _, want := range []string{"Command queued: host.reboot", "Deployment created", "Control", "Access"} {
		if !strings.Contains(body, want) {
			t.Errorf("activity page missing %q", want)
		}
	}
	if strings.Contains(body, "Alert dismissed") || strings.Contains(body, "category=alerts") {
		t.Error("activity page still shows alert lifecycle entries")
	}
	rr = serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/activity?category=control", nil))
	body = rr.Body.String()
	if !strings.Contains(body, "Command queued: host.reboot") || strings.Contains(body, "Deployment created") {
		t.Errorf("control filter did not filter access events")
	}
}
