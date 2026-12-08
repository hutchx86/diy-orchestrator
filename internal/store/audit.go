package store

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"sync"
	"time"
)

const defaultAuditMaxBytes int64 = 16 << 20

// Audit appends security events as JSON lines. It never writes a token or a
// hash, only identifiers. When the file reaches its size limit it is renamed
// to audit.jsonl.1 and a fresh file is opened; five old files are kept.
type Audit struct {
	mu   sync.Mutex
	f    *os.File
	path string
	max  int64
	size int64
}

func openAudit(path string, maxBytes int64) (*Audit, error) {
	if maxBytes <= 0 {
		maxBytes = defaultAuditMaxBytes
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("store: open audit log: %w", err)
	}
	size := int64(0)
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}
	return &Audit{f: f, path: path, max: maxBytes, size: size}, nil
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
	line = append(line, '\n')
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.max > 0 && a.size+int64(len(line)) > a.max {
		a.rotateLocked()
	}
	if a.f == nil {
		return
	}
	n, err := a.f.Write(line)
	a.size += int64(n)
	if err != nil {
		log.Printf("store: audit write: %v", err)
	}
}

func (a *Audit) rotateLocked() {
	if a.path == "" {
		return
	}
	if err := a.f.Close(); err != nil {
		log.Printf("store: close audit for rotation: %v", err)
	}
	const backups = 5
	_ = os.Remove(a.path + "." + strconv.Itoa(backups))
	for i := backups - 1; i >= 1; i-- {
		_ = os.Rename(a.path+"."+strconv.Itoa(i), a.path+"."+strconv.Itoa(i+1))
	}
	if err := os.Rename(a.path, a.path+".1"); err != nil {
		log.Printf("store: rotate audit: %v", err)
	}
	f, err := os.OpenFile(a.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("store: reopen audit after rotation: %v", err)
		a.f = nil
		a.size = 0
		return
	}
	a.f = f
	a.size = 0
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
