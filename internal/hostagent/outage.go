package hostagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/info"
)

// outageState is the only state the agent persists. It lets a restarted agent
// finish an outage that started in the previous process.
type outageState struct {
	Start     time.Time `json:"start"`
	Failures  int       `json:"failures"`
	LastError string    `json:"last_error,omitempty"`
	Restarted bool      `json:"restarted,omitempty"`
}

type outageTracker struct {
	mu     sync.Mutex
	path   string
	state  *outageState
	logger *log.Logger
}

func newOutageTracker(stateDir string, logger *log.Logger) (*outageTracker, error) {
	t := &outageTracker{logger: logger}
	if stateDir == "" {
		return t, nil
	}
	t.path = filepath.Join(stateDir, "outage.json")
	data, err := os.ReadFile(t.path)
	switch {
	case err == nil:
		var st outageState
		if err := json.Unmarshal(data, &st); err != nil {
			return nil, fmt.Errorf("parse %s: %w", t.path, err)
		}
		if st.Start.IsZero() {
			return nil, fmt.Errorf("parse %s: start is missing", t.path)
		}
		st.Restarted = true
		t.state = &st
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, fmt.Errorf("read %s: %w", t.path, err)
	}
	return t, nil
}

// pending returns the outage to attach to the next report. The end is the
// report's collection time; a failed attempt simply produces another report
// with a later end.
func (t *outageTracker) pending(now time.Time) *info.Outage {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state == nil {
		return nil
	}
	return &info.Outage{
		Start:     t.state.Start.UTC(),
		End:       now.UTC(),
		Failures:  t.state.Failures,
		LastError: t.state.LastError,
		Restarted: t.state.Restarted,
	}
}

func (t *outageTracker) fail(now time.Time, err error) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state == nil {
		t.state = &outageState{Start: now.UTC()}
	}
	t.state.Failures++
	if err != nil {
		t.state.LastError = truncate(err.Error(), 200)
	}
	if t.path == "" {
		return
	}
	if saveErr := t.save(); saveErr != nil {
		t.logf("state: save outage: %v", saveErr)
	}
}

func (t *outageTracker) succeed() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state == nil {
		return
	}
	t.state = nil
	if t.path == "" {
		return
	}
	if err := os.Remove(t.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.logf("state: remove outage: %v", err)
	}
}

func (t *outageTracker) save() error {
	dir := filepath.Dir(t.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	// MkdirAll leaves an existing directory's mode alone, and the repo
	// invariant is a 0700 state directory.
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("chmod %s: %w", dir, err)
	}
	data, err := json.Marshal(t.state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".outage-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		f.Close()
		os.Remove(tmp)
	}
	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, t.path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (t *outageTracker) logf(format string, args ...any) {
	if t.logger != nil {
		t.logger.Printf(format, args...)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
