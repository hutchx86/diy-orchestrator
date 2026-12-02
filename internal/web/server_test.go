package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/config"
	"github.com/hutchx86/diy-orchestrator/internal/mock"
	"github.com/hutchx86/diy-orchestrator/internal/poll"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	cfg := &config.Config{Targets: []config.Target{
		{Name: "demo-hub", Kind: "diy-sdwan", URL: "http://mock.invalid/sdwan"},
		{Name: "demo-key", Kind: "diy-key", URL: "http://mock.invalid/key"},
	}}
	p := poll.New(cfg, &mock.Source{})
	p.PollOnce(context.Background())
	s, err := New(p, 15*time.Second)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func get(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
	return rr
}

func TestFleetPage(t *testing.T) {
	s := testServer(t)
	rr := get(t, s, "/")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	body := rr.Body.String()
	for _, want := range []string{"Fleet overview", "sdwan-hub", "hallway-key", "diy-sdwan", "diy-key"} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}

func TestHealthz(t *testing.T) {
	s := testServer(t)
	rr := get(t, s, "/healthz")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	if got := strings.TrimSpace(rr.Body.String()); got != `{"status":"ok"}` {
		t.Fatalf("body = %q", got)
	}
}

func TestFleetJSON(t *testing.T) {
	s := testServer(t)
	rr := get(t, s, "/api/v1/fleet")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	var resp struct {
		Schema  string            `json:"schema"`
		Devices []json.RawMessage `json:"devices"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Schema != "diy.orchestrator.fleet/v1" {
		t.Fatalf("schema = %q", resp.Schema)
	}
	if len(resp.Devices) != 2 {
		t.Fatalf("devices = %d, want 2", len(resp.Devices))
	}
}

func TestStaticAsset(t *testing.T) {
	s := testServer(t)
	rr := get(t, s, "/static/app.css")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), "--bg") {
		t.Fatal("stylesheet does not look like app.css")
	}
}
