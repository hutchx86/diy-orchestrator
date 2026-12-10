package web

import (
	"bytes"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type managedTestIntegration struct {
	kind    string
	starts  int
	stops   int
	running bool
}

func (m *managedTestIntegration) Metadata() integrations.Metadata {
	return integrations.Metadata{Kind: m.kind, Path: m.kind, Name: m.kind, Class: "k-other"}
}
func (m *managedTestIntegration) Actions() []control.Action     { return nil }
func (m *managedTestIntegration) Install() integrations.Install { return integrations.Install{} }
func (m *managedTestIntegration) GroupSummary(string) string    { return "" }
func (m *managedTestIntegration) PrimaryMetric() string         { return "" }
func (m *managedTestIntegration) NavNodes() []string            { return []string{"deployments"} }
func (m *managedTestIntegration) Start() error {
	m.starts++
	m.running = true
	return nil
}
func (m *managedTestIntegration) Stop() error {
	m.stops++
	m.running = false
	return nil
}
func (m *managedTestIntegration) Running() bool { return m.running }

func TestSettingsToggleStartsAndStopsManagedIntegration(t *testing.T) {
	st, err := store.Open(t.TempDir(), bytes.Repeat([]byte{7}, 32), store.Options{
		KeyTTL:         2 * time.Hour,
		KeyRenewWindow: time.Hour,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	item := &managedTestIntegration{kind: "diy-managed"}
	reg, err := integrations.New(item)
	if err != nil {
		t.Fatalf("integrations.New: %v", err)
	}
	srv, err := New(Config{
		Store:                st,
		DevNoAuth:            true,
		Integrations:         reg,
		IntegrationPrefsPath: filepath.Join(t.TempDir(), "integrations.json"),
		StaleAfter:           time.Minute,
		ReportsPerMinute:     60,
		Now:                  func() time.Time { return time.Unix(0, 0) },
	})
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}

	if rec := postSettings(t, srv, "/settings/integrations/diy-managed/disable", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("disable = %d, want 303", rec.Code)
	}
	if item.stops != 1 || item.running {
		t.Fatalf("after disable starts=%d stops=%d running=%v", item.starts, item.stops, item.running)
	}

	if rec := postSettings(t, srv, "/settings/integrations/diy-managed/enable", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("enable = %d, want 303", rec.Code)
	}
	if item.starts != 1 || !item.running {
		t.Fatalf("after enable starts=%d stops=%d running=%v", item.starts, item.stops, item.running)
	}

	srv.Close()
	if item.stops != 2 || item.running {
		t.Fatalf("after Close starts=%d stops=%d running=%v", item.starts, item.stops, item.running)
	}
}
