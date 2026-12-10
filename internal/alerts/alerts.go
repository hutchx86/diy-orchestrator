// Package alerts keeps the orchestrator's alert history. Active alerts are
// derived from the latest reports by the web package; this store persists the
// first/last sighting and whether an operator dismissed an alert. Dismissed
// and resolved alerts stay in the file so the list remains an audit trail.
package alerts

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type Alert struct {
	ID          string     `json:"id"`
	ProjectID   string     `json:"project_id"`
	ProjectName string     `json:"project_name"`
	Kind        string     `json:"kind,omitempty"`
	Key         string     `json:"key"`
	Severity    string     `json:"severity"`
	Title       string     `json:"title"`
	Detail      string     `json:"detail"`
	FirstSeen   time.Time  `json:"first_seen"`
	LastSeen    time.Time  `json:"last_seen"`
	DismissedAt *time.Time `json:"dismissed_at,omitempty"`
	ResolvedAt  *time.Time `json:"resolved_at,omitempty"`
}

type Input struct {
	ID          string
	ProjectID   string
	ProjectName string
	Kind        string
	Key         string
	Severity    string
	Title       string
	Detail      string
}

type persisted struct {
	Schema string   `json:"schema"`
	Alerts []*Alert `json:"alerts"`
}

const schema = "diy.orchestrator.alerts/v1"

var ErrNotFound = errors.New("alerts: alert not found")

type Logger func(event string, fields map[string]any)

// Event is one alert lifecycle change for an outbound notifier.
type Event struct {
	Status string    `json:"status"`
	Alert  Alert     `json:"alert"`
	At     time.Time `json:"at"`
}

type Notifier func(Event)

type Store struct {
	path     string
	mu       sync.RWMutex
	byID     map[string]*Alert
	now      func() time.Time
	logger   Logger
	notifier Notifier
}

func (s *Store) SetLogger(logger Logger) { s.logger = logger }

func (s *Store) SetNotifier(notifier Notifier) { s.notifier = notifier }

func (s *Store) notify(ev Event) {
	if s.notifier != nil {
		s.notifier(ev)
	}
}

func (s *Store) log(event string, a *Alert, actor string) {
	if s.logger == nil || a == nil {
		return
	}
	fields := map[string]any{
		"project_id": a.ProjectID, "alert_id": a.ID, "key": a.Key,
		"severity": a.Severity, "title": a.Title,
	}
	if actor != "" {
		fields["actor"] = actor
	}
	s.logger(event, fields)
}

func Open(path string) (*Store, error) {
	s := &Store{path: path, byID: make(map[string]*Alert), now: time.Now}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("alerts: read: %w", err)
	}
	var p persisted
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("alerts: parse: %w", err)
	}
	if p.Schema != schema {
		return nil, fmt.Errorf("alerts: schema %q, want %q", p.Schema, schema)
	}
	for _, a := range p.Alerts {
		if a == nil || a.ID == "" {
			return nil, errors.New("alerts: alert with empty id")
		}
		s.byID[a.ID] = a
	}
	return s, nil
}

// Sync reconciles the current report-derived alerts with the stored history.
// New sightings clear an old resolved/dismissed state; disappeared alerts are
// marked resolved rather than deleted.
func (s *Store) Sync(current []Input) error {
	s.mu.Lock()
	now := s.now().UTC()
	seen := make(map[string]bool, len(current))
	dirty := false
	var events []Event
	for _, in := range current {
		if in.ID == "" {
			continue
		}
		seen[in.ID] = true
		a := s.byID[in.ID]
		opened := false
		if a == nil {
			a = &Alert{ID: in.ID, FirstSeen: now}
			s.byID[in.ID] = a
			dirty = true
			opened = true
		} else if a.ResolvedAt != nil {
			// A returning condition is a new alert, not a dismissed old one.
			a.ResolvedAt = nil
			a.DismissedAt = nil
			dirty = true
			opened = true
		}
		if a.LastSeen.IsZero() || now.Sub(a.LastSeen) > time.Minute {
			a.LastSeen = now
			dirty = true
		}
		if a.ProjectID != in.ProjectID || a.ProjectName != in.ProjectName ||
			a.Kind != in.Kind || a.Key != in.Key || a.Severity != in.Severity ||
			a.Title != in.Title || a.Detail != in.Detail {
			a.ProjectID, a.ProjectName, a.Kind, a.Key = in.ProjectID, in.ProjectName, in.Kind, in.Key
			a.Severity, a.Title, a.Detail = in.Severity, in.Title, in.Detail
			dirty = true
		}
		if opened {
			s.log("alert_opened", a, "")
			events = append(events, Event{Status: "opened", Alert: *a, At: now})
		}
	}
	for id, a := range s.byID {
		if !seen[id] && a.ResolvedAt == nil {
			t := now
			a.ResolvedAt = &t
			dirty = true
			s.log("alert_resolved", a, "")
			events = append(events, Event{Status: "resolved", Alert: *a, At: now})
		}
	}
	// Bound the history. Resolved and dismissed entries are useful for a while,
	// but report-controlled IDs must not grow memory and the file forever.
	const alertRetention = 30 * 24 * time.Hour
	const maxAlerts = 5000
	for id, a := range s.byID {
		end := a.ResolvedAt
		if a.DismissedAt != nil && (end == nil || a.DismissedAt.After(*end)) {
			end = a.DismissedAt
		}
		if end != nil && now.Sub(*end) > alertRetention {
			delete(s.byID, id)
			dirty = true
		}
	}
	if len(s.byID) > maxAlerts {
		type aged struct {
			id string
			at time.Time
		}
		old := make([]aged, 0, len(s.byID))
		for id, a := range s.byID {
			if a.ResolvedAt == nil && a.DismissedAt == nil {
				continue
			}
			at := a.FirstSeen
			if a.ResolvedAt != nil {
				at = *a.ResolvedAt
			}
			old = append(old, aged{id, at})
		}
		sort.Slice(old, func(i, j int) bool { return old[i].at.Before(old[j].at) })
		for _, entry := range old {
			if len(s.byID) <= maxAlerts {
				break
			}
			delete(s.byID, entry.id)
			dirty = true
		}
	}
	var err error
	if dirty {
		err = s.saveLocked()
	}
	s.mu.Unlock()
	for _, ev := range events {
		s.notify(ev)
	}
	return err
}

func (s *Store) Dismiss(id string) error {
	return s.DismissBy(id, "")
}

func (s *Store) DismissBy(id, actor string) error {
	s.mu.Lock()
	a := s.byID[id]
	if a == nil {
		s.mu.Unlock()
		return ErrNotFound
	}
	if a.DismissedAt != nil || a.ResolvedAt != nil {
		s.mu.Unlock()
		return nil
	}
	t := s.now().UTC()
	a.DismissedAt = &t
	if err := s.saveLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.log("alert_dismissed", a, actor)
	ev := Event{Status: "dismissed", Alert: *a, At: t}
	s.mu.Unlock()
	s.notify(ev)
	return nil
}

// Active reports whether id is present and neither dismissed nor resolved.
func (s *Store) Active(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a := s.byID[id]
	return a != nil && a.ResolvedAt == nil && a.DismissedAt == nil
}

func (s *Store) CountActive() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, a := range s.byID {
		if a.ResolvedAt == nil && a.DismissedAt == nil {
			n++
		}
	}
	return n
}

func (s *Store) List() []Alert {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Alert, 0, len(s.byID))
	for _, a := range s.byID {
		out = append(out, *a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai, aj := out[i], out[j]
		ia := ai.ResolvedAt == nil && ai.DismissedAt == nil
		ja := aj.ResolvedAt == nil && aj.DismissedAt == nil
		if ia != ja {
			return ia
		}
		si, sj := severityRank(ai.Severity), severityRank(aj.Severity)
		if si != sj {
			return si > sj
		}
		return ai.LastSeen.After(aj.LastSeen)
	})
	return out
}

func severityRank(s string) int {
	switch s {
	case "error":
		return 3
	case "warn":
		return 2
	default:
		return 1
	}
}

func (s *Store) saveLocked() error {
	p := persisted{Schema: schema, Alerts: make([]*Alert, 0, len(s.byID))}
	for _, a := range s.byID {
		p.Alerts = append(p.Alerts, a)
	}
	sort.Slice(p.Alerts, func(i, j int) bool { return p.Alerts[i].ID < p.Alerts[j].ID })
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".alerts-*.json.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.path)
}
