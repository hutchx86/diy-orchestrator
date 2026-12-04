package hostagent

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOutageTrackerPersistsAndUsesPrivateState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	logger := log.New(io.Discard, "", 0)
	now := fixedNow()

	tracker, err := newOutageTracker(dir, logger)
	if err != nil {
		t.Fatalf("newOutageTracker: %v", err)
	}
	tracker.fail(now, errors.New("report: HTTP 500"))

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("state directory mode = %o, want 700", got)
	}
	path := filepath.Join(dir, "outage.json")
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("outage file mode = %o, want 600", got)
	}

	reloaded, err := newOutageTracker(dir, logger)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	pending := reloaded.pending(now.Add(time.Minute))
	if pending == nil {
		t.Fatal("reloaded tracker has no pending outage")
	}
	if pending.Failures != 1 || !pending.Restarted {
		t.Fatalf("pending = %+v, want one failure marked restarted", pending)
	}
	if !pending.Start.Equal(now) || !pending.End.Equal(now.Add(time.Minute)) {
		t.Fatalf("pending range = %s to %s", pending.Start, pending.End)
	}

	reloaded.succeed()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outage file still exists after success: %v", err)
	}
}
