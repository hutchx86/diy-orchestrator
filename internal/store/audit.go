package store

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sync"
	"time"
)

// Audit appends security events as JSON lines. It never writes a token or a
// hash, only identifiers.
type Audit struct {
	mu sync.Mutex
	f  *os.File
}

func openAudit(path string) (*Audit, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("store: open audit log: %w", err)
	}
	return &Audit{f: f}, nil
}

// Log appends one event. A write failure is logged but does not block the
// operation that produced the event.
func (a *Audit) Log(event string, fields map[string]any) {
	if a == nil || a.f == nil {
		return
	}
	rec := make(map[string]any, len(fields)+2)
	rec["ts"] = time.Now().UTC().Format(time.RFC3339Nano)
	rec["event"] = event
	for k, v := range fields {
		rec[k] = v
	}
	line, err := json.Marshal(rec)
	if err != nil {
		log.Printf("store: audit encode: %v", err)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.f.Write(append(line, '\n')); err != nil {
		log.Printf("store: audit write: %v", err)
	}
}

// Close closes the audit file.
func (a *Audit) Close() error {
	if a == nil || a.f == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.f.Close()
}
