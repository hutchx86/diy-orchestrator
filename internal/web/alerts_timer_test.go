package web

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
	alertstore "github.com/hutchx86/diy-orchestrator/internal/alerts"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestAlertsFireWithoutAPageView(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, bytes.Repeat([]byte{6}, 32), store.Options{KeyTTL: 24 * time.Hour, KeyRenewWindow: 8 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	alerts, err := alertstore.Open(filepath.Join(dir, "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan alertstore.Event, 8)
	alerts.SetNotifier(func(ev alertstore.Event) {
		select {
		case events <- ev:
		default:
		}
	})
	// A project that has never reported is an alert on its own.
	p, _ := project(t, st, "silent", "diy-key")

	srv, err := New(Config{
		Store:               st,
		Alerts:              alerts,
		Integrations:        builtin.MustNew(),
		MaintenanceInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	select {
	case ev := <-events:
		if ev.Status != "opened" || ev.Alert.ProjectID != p.ID {
			t.Fatalf("event = %s for %s", ev.Status, ev.Alert.ProjectID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notification without a page view")
	}
}
