package alerts

import (
	"path/filepath"
	"testing"
	"time"
)

func TestNotifierSeesLifecycleEvents(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	s.SetNotifier(func(ev Event) { got = append(got, ev.Status) })
	input := Input{ID: "p-1", ProjectID: "p", ProjectName: "Project", Key: "health", Severity: "warn", Title: "Health"}
	if err := s.Sync([]Input{input}); err != nil {
		t.Fatal(err)
	}
	if err := s.Dismiss("p-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"opened", "dismissed", "resolved"}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}
}

func TestSyncDismissResolveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	input := Input{
		ID: "p-1", ProjectID: "p", ProjectName: "Project",
		Key: "health", Severity: "error", Title: "Health error", Detail: "degraded",
	}
	if err := s.Sync([]Input{input}); err != nil {
		t.Fatal(err)
	}
	if got := s.CountActive(); got != 1 {
		t.Fatalf("active = %d, want 1", got)
	}
	if err := s.Dismiss("p-1"); err != nil {
		t.Fatal(err)
	}
	if got := s.CountActive(); got != 0 {
		t.Fatalf("active after dismiss = %d, want 0", got)
	}
	if err := s.Sync([]Input{input}); err != nil {
		t.Fatal(err)
	}
	got := s.List()
	if len(got) != 1 || got[0].DismissedAt == nil || got[0].ResolvedAt != nil {
		t.Fatalf("dismissed alert changed on resync: %+v", got)
	}
	if err := s.Sync(nil); err != nil {
		t.Fatal(err)
	}
	got = s.List()
	if len(got) != 1 || got[0].ResolvedAt == nil {
		t.Fatalf("alert did not resolve: %+v", got)
	}
	if err := s.Sync([]Input{input}); err != nil {
		t.Fatal(err)
	}
	got = s.List()
	if len(got) != 1 || got[0].ResolvedAt != nil || got[0].DismissedAt != nil {
		t.Fatalf("returning alert did not reopen: %+v", got)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.CountActive(); got != 1 {
		t.Fatalf("active after reopen = %d, want 1", got)
	}
}
