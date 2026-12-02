package poll

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/config"
	"github.com/hutchx86/diy-orchestrator/internal/info"
)

func doc() info.DeviceInfo {
	return info.DeviceInfo{
		Schema: info.SchemaV1,
		Kind:   "diy-key",
		Instance: info.Instance{
			ID:     "key-1",
			Name:   "Key 1",
			Health: "ok",
		},
		Metrics: []info.Metric{
			{Key: "cpu.percent", Label: "CPU", Unit: "percent", Value: 12.0},
			{Key: "model", Label: "Model", Unit: "text", Value: "UP-AI-KEY"},
		},
	}
}

func TestHTTPSourceFetch(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/api/v1/info" {
			t.Errorf("path = %q, want /api/v1/info", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc())
	}))
	defer srv.Close()

	t.Setenv("DIY_TEST_HTTP_TOKEN", "abc")
	src := HTTPSource{Timeout: time.Second}
	got, err := src.Fetch(context.Background(), config.Target{
		Name: "key", Kind: "diy-key", URL: srv.URL, TokenEnv: "DIY_TEST_HTTP_TOKEN",
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got.Instance.ID != "key-1" {
		t.Fatalf("instance = %q", got.Instance.ID)
	}
	if gotAuth != "Bearer abc" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if got.CollectedAt.IsZero() {
		t.Fatal("CollectedAt was not filled")
	}
}

func TestHTTPSourceHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := HTTPSource{}.Fetch(context.Background(), config.Target{Name: "k", URL: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v, want a 401 error", err)
	}
}

func TestHTTPSourceRejectsInvalidPayload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"schema":"wrong"}`))
	}))
	defer srv.Close()
	_, err := HTTPSource{}.Fetch(context.Background(), config.Target{Name: "k", URL: srv.URL})
	if err == nil || !strings.Contains(err.Error(), "schema") {
		t.Fatalf("err = %v, want a schema error", err)
	}
}

type flaky struct {
	err   error
	calls int
}

func (f *flaky) Fetch(context.Context, config.Target) (info.DeviceInfo, error) {
	f.calls++
	if f.err != nil {
		return info.DeviceInfo{}, f.err
	}
	return doc(), nil
}

func oneTarget() *config.Config {
	return &config.Config{Targets: []config.Target{
		{Name: "key", Kind: "diy-key", URL: "http://key.invalid"},
	}}
}

func TestPollerKeepsLastGood(t *testing.T) {
	src := &flaky{}
	p := New(oneTarget(), src)
	ctx := context.Background()

	p.PollOnce(ctx)
	e := p.Snapshot()[0]
	if !e.HasInfo || e.Err != nil {
		t.Fatalf("first poll: hasInfo=%v err=%v", e.HasInfo, e.Err)
	}

	src.err = errors.New("down")
	p.PollOnce(ctx)
	e = p.Snapshot()[0]
	if !e.HasInfo {
		t.Fatal("last good payload was dropped")
	}
	if e.Err == nil {
		t.Fatal("expected the poll error to be recorded")
	}
	if len(e.History) != 1 {
		t.Fatalf("history = %d, want 1", len(e.History))
	}
}

func TestHistoryCapped(t *testing.T) {
	p := New(oneTarget(), &flaky{})
	for i := 0; i < MaxHistory+5; i++ {
		p.PollOnce(context.Background())
	}
	if got := len(p.Snapshot()[0].History); got != MaxHistory {
		t.Fatalf("history = %d, want %d", got, MaxHistory)
	}
}

func TestNumericMetricsSkipsText(t *testing.T) {
	m := numericMetrics(doc())
	if _, ok := m["cpu.percent"]; !ok {
		t.Fatal("numeric metric missing")
	}
	if _, ok := m["model"]; ok {
		t.Fatal("text metric should not enter history")
	}
}
