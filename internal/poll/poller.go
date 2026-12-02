package poll

import (
	"context"
	"sync"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/config"
	"github.com/hutchx86/diy-orchestrator/internal/info"
)

// MaxHistory is the number of samples kept per target for sparklines.
const MaxHistory = 40

// Entry is the cached state of one target.
type Entry struct {
	Target    config.Target
	Info      info.DeviceInfo
	HasInfo   bool
	Err       error
	FetchedAt time.Time
	History   []map[string]float64
}

// Poller fetches every target and keeps the last good payload.
type Poller struct {
	cfg        *config.Config
	src        Source
	maxHistory int
	now        func() time.Time

	mu      sync.RWMutex
	entries []Entry
}

// New builds a poller over the configured targets.
func New(cfg *config.Config, src Source) *Poller {
	entries := make([]Entry, len(cfg.Targets))
	for i, t := range cfg.Targets {
		entries[i] = Entry{Target: t}
	}
	return &Poller{
		cfg:        cfg,
		src:        src,
		maxHistory: MaxHistory,
		now:        time.Now,
		entries:    entries,
	}
}

// Run polls immediately, then on the configured interval until ctx ends.
func (p *Poller) Run(ctx context.Context, interval time.Duration) {
	p.PollOnce(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.PollOnce(ctx)
		}
	}
}

// PollOnce fetches all targets concurrently. A failure keeps the last good
// payload and records the error, so one broken device does not blank the UI.
func (p *Poller) PollOnce(ctx context.Context) {
	type fetched struct {
		idx int
		dev info.DeviceInfo
		err error
	}
	results := make([]fetched, len(p.entries))
	var wg sync.WaitGroup
	for i := range p.entries {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			dev, err := p.src.Fetch(ctx, p.entries[i].Target)
			results[i] = fetched{idx: i, dev: dev, err: err}
		}(i)
	}
	wg.Wait()

	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range results {
		e := &p.entries[r.idx]
		if r.err != nil {
			e.Err = r.err
			continue
		}
		e.Info = r.dev
		e.HasInfo = true
		e.Err = nil
		e.FetchedAt = now
		e.History = append(e.History, numericMetrics(r.dev))
		if len(e.History) > p.maxHistory {
			e.History = e.History[len(e.History)-p.maxHistory:]
		}
	}
}

// Snapshot returns a stable copy for rendering.
func (p *Poller) Snapshot() []Entry {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]Entry, len(p.entries))
	copy(out, p.entries)
	for i := range out {
		out[i].History = append([]map[string]float64(nil), p.entries[i].History...)
	}
	return out
}

func numericMetrics(d info.DeviceInfo) map[string]float64 {
	m := make(map[string]float64, len(d.Metrics))
	for _, metric := range d.Metrics {
		if v, ok := info.Number(metric.Value); ok {
			m[metric.Key] = v
		}
	}
	return m
}
