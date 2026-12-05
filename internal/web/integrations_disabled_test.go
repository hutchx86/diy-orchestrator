package web

import (
	"bytes"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
	alertstore "github.com/hutchx86/diy-orchestrator/internal/alerts"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

const deploymentsNav = `href="/deployments"><span class="dot"></span>Deployments`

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
	srv, err := New(Config{
		Store:            st,
		Alerts:           alerts,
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

	for _, kind := range disabled {
		project, _, err := st.CreateProject("disabled-"+strings.TrimPrefix(kind, "diy-"), kind, 0)
		if err != nil {
			t.Fatalf("create %s: %v", kind, err)
		}
		rec := get(t, srv, "/deployments/"+project.ID)
		if rec.Code != http.StatusOK {
			t.Errorf("GET /deployments/%s for %s = %d", project.ID, kind, rec.Code)
		}
		if body := rec.Body.String(); strings.Contains(body, "That action is not available") {
			t.Errorf("%s deployment page reported an unavailable action:\n%s", kind, body)
		}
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
	for _, kind := range []string{"diy-port", "diy-key", "diy-sdwan", "diy-switch", "diy-phone"} {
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
	if err := reg.SetEnabled("diy-port", true); err != nil {
		t.Fatal(err)
	}
	if body := get(t, srv, "/").Body.String(); !strings.Contains(body, deploymentsNav) {
		t.Fatal("Deployments nav did not return when an integration was re-enabled")
	}
}
