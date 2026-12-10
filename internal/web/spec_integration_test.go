package web

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
	"github.com/hutchx86/diy-orchestrator/integrations/spec"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestSpecOnlyIntegrationWorksEndToEnd(t *testing.T) {
	now := time.Now().UTC()
	discovered, errs := spec.LoadDir("../../examples/integrations")
	if len(errs) != 0 {
		t.Fatalf("manifest errors: %v", errs)
	}
	items := append(builtin.Items(), discovered...)
	reg, err := integrations.New(items...)
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	st, err := store.Open(t.TempDir(), bytes.Repeat([]byte{9}, 32), store.Options{
		KeyTTL:         24 * time.Hour,
		KeyRenewWindow: 8 * time.Hour,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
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

	project, _, err := st.CreateProject("demo-1", "diy-demo", 0)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	report := info.DeviceInfo{
		Schema:       info.SchemaV1,
		CollectedAt:  now,
		Kind:         "diy-demo",
		Instance:     info.Instance{ID: "demo-1", Name: "demo-1", Health: "ok"},
		Capabilities: []string{"demo.ping"},
		Entities: []info.Entity{{
			ID: "w1", Kind: "widget", Name: "Widget One", Health: "ok",
			States:  []info.State{{Key: "status", Value: "ready", Severity: "ok"}},
			Metrics: []info.Metric{{Key: "value", Value: 7, Unit: "count"}},
		}},
	}
	if err := st.RecordReport(project.ID, project.Keys[0].ID, report, now); err != nil {
		t.Fatalf("RecordReport: %v", err)
	}

	catalog := get(t, srv, "/deployments/new").Body.String()
	if !strings.Contains(catalog, "diy-demo") {
		t.Fatalf("manifest integration is missing from the catalog:\n%s", catalog)
	}
	page := get(t, srv, "/deployments/"+project.ID).Body.String()
	for _, want := range []string{"Widgets", "Widget One", "ready", "Ping"} {
		if !strings.Contains(page, want) {
			t.Errorf("deployment page is missing %q:\n%s", want, page)
		}
	}
	install := get(t, srv, "/install/diy-demo.sh")
	if install.Code != http.StatusOK || !strings.Contains(install.Body.String(), "diy-demo installer placeholder") {
		t.Fatalf("install route = %d: %s", install.Code, install.Body.String())
	}
}
