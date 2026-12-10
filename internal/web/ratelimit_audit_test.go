package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestRateLimitedReportsDoNotFloodAudit(t *testing.T) {
	now := time.Now().UTC()
	dir := t.TempDir()
	st, err := store.Open(dir, bytes.Repeat([]byte{6}, 32), store.Options{KeyTTL: 24 * time.Hour, KeyRenewWindow: 8 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := New(Config{
		Store: st, DevNoAuth: true, Integrations: builtin.MustNew(),
		ReportsPerMinute: 60, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	_, key := project(t, st, "noisy", "diy-key")

	handler := srv.Handler()
	limited := 0
	for i := 0; i < 200; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/report", bytes.NewReader(reportBody("diy-key", now)))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		if serve(handler, req).Code == http.StatusTooManyRequests {
			limited++
		}
	}
	log, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Count(log, []byte(`"report_rate_limited"`))
	if limited < 100 || lines == 0 || lines > 10 {
		t.Fatalf("%d refused reports wrote %d audit lines, want a few", limited, lines)
	}
}
