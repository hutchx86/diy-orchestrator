package demo

import (
	"bytes"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestSeedProducesValidReports(t *testing.T) {
	st, err := store.Open(t.TempDir(), bytes.Repeat([]byte{7}, 32), store.Options{
		KeyTTL: time.Hour, KeyRenewWindow: time.Minute,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	if err := Seed(st); err != nil {
		t.Fatalf("Seed: %v", err)
	}
	projects := st.Snapshot()
	if len(projects) == 0 {
		t.Fatal("Seed created no projects")
	}
	for _, p := range projects {
		if p.Report == nil {
			t.Errorf("%s: no report recorded", p.Name)
		}
	}
}
