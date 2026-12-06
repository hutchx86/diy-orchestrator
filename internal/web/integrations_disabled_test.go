package web

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
	alertstore "github.com/hutchx86/diy-orchestrator/internal/alerts"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

const deploymentsNav = `href="/deployments"><span class="dot"></span>Deployments`
const hostsNav = `href="/hosts"><span class="dot"></span>Hosts`

func TestUIRespondsWithIntegrationsDisabled(t *testing.T) {
	st, err := store.Open(t.TempDir(), bytes.Repeat([]byte{9}, 32), store.Options{
		KeyTTL:         24 * time.Hour,
		KeyRenewWindow: 8 * time.Hour,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	alerts, err := alertstore.Open(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatalf("alerts.Open: %v", err)
	}
	reg, err := builtin.New()
	if err != nil {
		t.Fatalf("builtin.New: %v", err)
	}
	disabled := []string{"diy-port", "diy-key", "diy-sdwan"}
	for _, kind := range disabled {
		if err := reg.SetEnabled(kind, false); err != nil {
			t.Fatalf("disable %s: %v", kind, err)
		}
	}
	auditPath := filepath.Join(t.TempDir(), "audit.json")
	srv, err := New(Config{
		Store:            st,
		Alerts:           alerts,
		AuditPath:        auditPath,
		DevNoAuth:        true,
		Integrations:     reg,
		StaleAfter:       time.Minute,
		ReportsPerMinute: 60,
		Now:              func() time.Time { return time.Unix(0, 0) },
	})
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}

	for _, path := range []string{"/", "/deployments", "/deployments/new", "/hosts", "/alerts", "/activity", "/settings"} {
		rec := get(t, srv, path)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d", path, rec.Code)
		}
	}
	// diy-switch and diy-phone still contribute deployment types, so the
	// Deployments nav entry stays while only the three reporting integrations
	// are disabled.
	if rec := get(t, srv, "/"); !strings.Contains(rec.Body.String(), deploymentsNav) {
		t.Error("Deployments nav disappeared while switch and phone still contribute")
	}
	if rec := get(t, srv, "/"); !strings.Contains(rec.Body.String(), hostsNav) {
		t.Error("Hosts nav disappeared while the host manager is enabled")
	}

	projects := make(map[string]store.ProjectView, len(disabled))
	for _, kind := range disabled {
		project, _, err := st.CreateProject("disabled-"+strings.TrimPrefix(kind, "diy-"), kind, 0)
		if err != nil {
			t.Fatalf("create %s: %v", kind, err)
		}
		projects[kind] = project
		if rec := get(t, srv, "/deployments/"+project.ID); rec.Code != http.StatusNotFound {
			t.Errorf("GET /deployments/%s for %s = %d, want 404", project.ID, kind, rec.Code)
		}
	}

	enabled, _, err := st.CreateProject("enabled-switch", "diy-switch", 0)
	if err != nil {
		t.Fatalf("create enabled project: %v", err)
	}
	ts := time.Unix(0, 0).UTC().Format(time.RFC3339Nano)
	hidden := projects["diy-port"]
	audit := fmt.Sprintf(
		"{\"ts\":%q,\"event\":\"project_created\",\"project_id\":%q,\"name\":%q,\"kind\":\"diy-port\"}\n"+
			"{\"ts\":%q,\"event\":\"project_created\",\"project_id\":%q,\"name\":%q,\"kind\":\"diy-switch\"}\n",
		ts, hidden.ID, hidden.Name, ts, enabled.ID, enabled.Name,
	)
	if err := os.WriteFile(auditPath, []byte(audit), 0o600); err != nil {
		t.Fatalf("write audit: %v", err)
	}

	list := get(t, srv, "/deployments").Body.String()
	fleet := get(t, srv, "/").Body.String()
	for _, kind := range disabled {
		project := projects[kind]
		for page, body := range map[string]string{"deployments": list, "fleet": fleet} {
			if strings.Contains(body, project.Name) {
				t.Errorf("disabled deployment %s appears on the %s page", project.Name, page)
			}
			if strings.Contains(body, project.ID) {
				t.Errorf("disabled deployment id %s appears on the %s page", project.ID, page)
			}
		}
	}
	for page, body := range map[string]string{"deployments": list, "fleet": fleet} {
		if strings.Contains(body, "integration disabled") || strings.Contains(body, "Integration disabled") {
			t.Errorf("the %s page still mentions a disabled integration", page)
		}
	}

	fleetJSON := get(t, srv, "/api/v1/fleet").Body.String()
	for _, kind := range disabled {
		project := projects[kind]
		if strings.Contains(fleetJSON, project.Name) || strings.Contains(fleetJSON, project.ID) {
			t.Errorf("fleet JSON still contains disabled deployment %s", project.Name)
		}
	}

	activity := get(t, srv, "/activity").Body.String()
	if strings.Contains(activity, hidden.Name) || strings.Contains(activity, hidden.ID) {
		t.Error("activity page still shows the disabled deployment")
	}
	if !strings.Contains(activity, enabled.Name) {
		t.Error("activity page lost the enabled deployment")
	}

	catalog := get(t, srv, "/deployments/new").Body.String()
	for _, kind := range disabled {
		if strings.Contains(catalog, kind) {
			t.Errorf("disabled integration %s still appears in the catalog", kind)
		}
	}
	if !strings.Contains(catalog, "Other") {
		t.Error("the fallback catalog entry is missing")
	}
}

func TestNavigationFollowsIntegrationContributions(t *testing.T) {
	st, err := store.Open(t.TempDir(), bytes.Repeat([]byte{9}, 32), store.Options{
		KeyTTL:         24 * time.Hour,
		KeyRenewWindow: 8 * time.Hour,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	reg, err := builtin.New()
	if err != nil {
		t.Fatalf("builtin.New: %v", err)
	}
	for _, kind := range reg.Kinds() {
		if err := reg.SetEnabled(kind, false); err != nil {
			t.Fatalf("disable %s: %v", kind, err)
		}
	}
	srv, err := New(Config{
		Store:            st,
		DevNoAuth:        true,
		Integrations:     reg,
		StaleAfter:       time.Minute,
		ReportsPerMinute: 60,
		Now:              func() time.Time { return time.Unix(0, 0) },
	})
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}

	if body := get(t, srv, "/").Body.String(); strings.Contains(body, deploymentsNav) {
		t.Fatal("Deployments nav is present with every integration disabled")
	}
	if body := get(t, srv, "/").Body.String(); strings.Contains(body, hostsNav) {
		t.Fatal("Hosts nav is present with the host manager disabled")
	}
	if rec := get(t, srv, "/hosts"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET /hosts with the host manager disabled = %d, want 404", rec.Code)
	}
	if err := reg.SetEnabled("diy-port", true); err != nil {
		t.Fatal(err)
	}
	if body := get(t, srv, "/").Body.String(); !strings.Contains(body, deploymentsNav) {
		t.Fatal("Deployments nav did not return when an integration was re-enabled")
	}
	if body := get(t, srv, "/").Body.String(); strings.Contains(body, hostsNav) {
		t.Fatal("Hosts nav returned without the host manager")
	}
	if err := reg.SetEnabled("diy-host", true); err != nil {
		t.Fatal(err)
	}
	if body := get(t, srv, "/").Body.String(); !strings.Contains(body, hostsNav) {
		t.Fatal("Hosts nav did not return when the host manager was re-enabled")
	}
	if rec := get(t, srv, "/hosts"); rec.Code != http.StatusOK {
		t.Fatalf("GET /hosts with the host manager enabled = %d, want 200", rec.Code)
	}
}

func TestFleetHidesDisabledIntegrations(t *testing.T) {
	now := time.Now().UTC()
	st, err := store.Open(t.TempDir(), bytes.Repeat([]byte{9}, 32), store.Options{
		KeyTTL:         24 * time.Hour,
		KeyRenewWindow: 8 * time.Hour,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	reg, err := builtin.New()
	if err != nil {
		t.Fatalf("builtin.New: %v", err)
	}
	for _, kind := range []string{"diy-port", "diy-sdwan"} {
		if err := reg.SetEnabled(kind, false); err != nil {
			t.Fatalf("disable %s: %v", kind, err)
		}
	}
	srv, err := New(Config{
		Store:            st,
		DevNoAuth:        true,
		Integrations:     reg,
		StaleAfter:       time.Minute,
		ReportsPerMinute: 60,
		Now:              func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}

	key, _ := project(t, st, "key-1", "diy-key")
	port, _ := project(t, st, "port-1", "diy-port")
	hub, _ := project(t, st, "hub-1", "diy-sdwan")
	report := infoFrom(reportBody("diy-port", now))
	report.Metrics = append(report.Metrics, info.Metric{
		Key: "port.only", Label: "PortOnlyMetric", Unit: "count", Value: 98765,
	})
	if err := st.RecordReport(port.ID, port.Keys[0].ID, report, now); err != nil {
		t.Fatalf("RecordReport: %v", err)
	}

	devices, healthy, degraded, _ := srv.buildDevices(integrationProjects(st.Snapshot()))
	if healthy+degraded != 1 {
		t.Fatalf("healthy+degraded = %d, want only the enabled deployment", healthy+degraded)
	}
	if len(devices) != 1 || devices[0].ID != key.ID {
		t.Fatalf("fleet devices = %+v, want only %s", devices, key.ID)
	}

	body := get(t, srv, "/").Body.String()
	for _, hidden := range []string{port.Name, hub.Name, port.ID, hub.ID, "Integration disabled", "PortOnlyMetric", "98765"} {
		if strings.Contains(body, hidden) {
			t.Errorf("fleet page still shows %q", hidden)
		}
	}
	if strings.Contains(body, `<div class="k">Disabled</div>`) {
		t.Error("fleet page still has the Disabled KPI")
	}
	if !strings.Contains(body, `href="/deployments/`+key.ID+`"`) {
		t.Error("enabled fleet card lost its link")
	}
	if rec := get(t, srv, "/deployments/"+port.ID); rec.Code != http.StatusNotFound {
		t.Errorf("GET disabled deployment = %d, want 404", rec.Code)
	}
}
