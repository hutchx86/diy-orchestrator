package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/alerts"
)

func TestWebhookPostsEvent(t *testing.T) {
	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request = %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode: %v", err)
		}
		got <- payload
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	w, err := NewWebhook(srv.URL, srv.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w.Notify(alerts.Event{
		Status: "opened",
		At:     time.Now().UTC(),
		Alert: alerts.Alert{
			ID: "alert-1", ProjectID: "p1", ProjectName: "port", Key: "health",
			Severity: "warn", Title: "Health", Detail: "degraded",
		},
	})
	select {
	case payload := <-got:
		if payload["status"] != "opened" {
			t.Fatalf("payload = %+v", payload)
		}
		alert, ok := payload["alert"].(map[string]any)
		if !ok || alert["project_name"] != "port" {
			t.Fatalf("alert = %+v", payload["alert"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("webhook was not delivered")
	}
	w.Close()
}

func TestWebhookRejectsBadURL(t *testing.T) {
	for _, endpoint := range []string{"", "ftp://example", "https://user:pass@example/x"} {
		if _, err := NewWebhook(endpoint, nil, nil); err == nil {
			t.Errorf("NewWebhook(%q) accepted", endpoint)
		}
	}
}
