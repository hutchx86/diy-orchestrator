package web

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func newHostCapabilityServer(t *testing.T, hostEnabled bool) (*Server, store.ProjectView, store.ProjectView) {
	t.Helper()
	st, err := store.Open(t.TempDir(), bytes.Repeat([]byte{5}, 32), store.Options{
		KeyTTL:         2 * time.Hour,
		KeyRenewWindow: time.Hour,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	reg, err := builtin.New()
	if err != nil {
		t.Fatalf("builtin.New: %v", err)
	}
	if !hostEnabled {
		if err := reg.SetEnabled("diy-host", false); err != nil {
			t.Fatalf("disable diy-host: %v", err)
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
	host, _, err := st.CreateProject("host-1", "diy-host", 0)
	if err != nil {
		t.Fatalf("create host: %v", err)
	}
	port, _, err := st.CreateProject("port-1", "diy-port", 0)
	if err != nil {
		t.Fatalf("create port: %v", err)
	}
	if err := st.SetHost(port.ID, host.ID); err != nil {
		t.Fatalf("SetHost: %v", err)
	}
	return srv, host, port
}

func TestHostManagerDisabledRemovesHostInstallUI(t *testing.T) {
	srv, host, port := newHostCapabilityServer(t, false)

	form := get(t, srv, "/setup/diy-port?mode=quick").Body.String()
	if strings.Contains(form, `name="host_id"`) {
		t.Error("quick install still offers a host dropdown")
	}
	if strings.Contains(form, host.Name) {
		t.Error("quick install still names the stored host")
	}
	if !strings.Contains(form, "The host manager is disabled") {
		t.Error("quick install does not explain why host install is unavailable")
	}

	quick := postSettings(t, srv, "/setup/diy-port", map[string]string{
		"mode": "quick", "name": "quick-from-host", "console": "192.0.2.1",
		"instance_name": "main", "accel": "auto", "host_id": host.ID,
	})
	if quick.Code != http.StatusOK || !strings.Contains(quick.Body.String(), "host manager is disabled") {
		t.Fatalf("quick create with a host = %d\n%s", quick.Code, quick.Body.String())
	}
	if _, ok := findProject(t, srv, "quick-from-host"); ok {
		t.Error("quick create made a project despite the disabled host manager")
	}

	manual := postSettings(t, srv, "/setup/diy-port", map[string]string{
		"mode": "manual", "name": "manual-from-host", "host_id": host.ID,
	})
	if manual.Code != http.StatusOK || !strings.Contains(manual.Body.String(), "host manager is disabled") {
		t.Fatalf("manual create with a host = %d\n%s", manual.Code, manual.Body.String())
	}
	if _, ok := findProject(t, srv, "manual-from-host"); ok {
		t.Error("manual create made a project despite the disabled host manager")
	}

	detail := get(t, srv, "/deployments/"+port.ID).Body.String()
	if strings.Contains(detail, host.Name) {
		t.Error("deployment page still names its host")
	}
	if strings.Contains(detail, `action="/deployments/`+port.ID+`/host"`) {
		t.Error("deployment page still offers host assignment")
	}

	assign := postSettings(t, srv, "/deployments/"+port.ID+"/host", map[string]string{"host_id": host.ID})
	if assign.Code != http.StatusNotFound {
		t.Fatalf("host assignment with the manager disabled = %d, want 404", assign.Code)
	}
}

func TestHostManagerEnabledOffersHostInstallUI(t *testing.T) {
	srv, host, port := newHostCapabilityServer(t, true)

	form := get(t, srv, "/setup/diy-port?mode=quick").Body.String()
	if !strings.Contains(form, `name="host_id"`) || !strings.Contains(form, host.Name) {
		t.Error("quick install does not offer the enabled host")
	}
	detail := get(t, srv, "/deployments/"+port.ID).Body.String()
	if !strings.Contains(detail, host.Name) || !strings.Contains(detail, `action="/deployments/`+port.ID+`/host"`) {
		t.Error("deployment page does not offer the enabled host")
	}
}

func findProject(t *testing.T, srv *Server, name string) (store.ProjectView, bool) {
	t.Helper()
	for _, p := range srv.cfg.Store.Snapshot() {
		if p.Name == name {
			return p, true
		}
	}
	return store.ProjectView{}, false
}
