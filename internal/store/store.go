package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	_ "modernc.org/sqlite"
)

const (
	projectsSchema     = "diy.orchestrator.projects/v1"
	defaultTTL         = 90 * 24 * time.Hour
	defaultRenewWindow = 30 * 24 * time.Hour
	defaultMaxKeys     = 5
	defaultHistory     = 120
	defaultRetention   = 7 * 24 * time.Hour
	legacyIDPrefix     = "prj_"
)

var (
	ErrNotFound     = errors.New("store: project or key not found")
	ErrUnauthorized = errors.New("store: unauthorized")
	ErrKindMismatch = errors.New("store: report kind does not match project kind")
	ErrTooManyKeys  = errors.New("store: too many active keys")
	ErrInvalid      = errors.New("store: invalid input")
)

// Options controls key lifetime, renewal and retained history.
type Options struct {
	KeyTTL         time.Duration
	KeyRenewWindow time.Duration
	MaxActiveKeys  int
	// MaxHistory is how many samples the UI receives and keeps in memory.
	MaxHistory int
	// SampleRetention is how long raw samples stay in SQLite.
	SampleRetention time.Duration
	// AuditMaxBytes bounds audit.jsonl before it rotates to audit.jsonl.1.
	AuditMaxBytes int64
}

// HostInstall records how a deployment was installed by a host agent. The
// fields are enough to retry the installer without storing its token or keys.
type HostInstall struct {
	Kind     string    `json:"kind"`
	Console  string    `json:"console,omitempty"`
	Instance string    `json:"instance,omitempty"`
	Parent   string    `json:"parent_iface,omitempty"`
	Accel    string    `json:"accel,omitempty"`
	QueuedAt time.Time `json:"queued_at"`
}

// Access levels, ordered from read-only to destructive.
const (
	AccessView         = "view"
	AccessEdit         = "edit"
	AccessDecommission = "decommission"
)

// AccessGrant gives one group or one user a level on a project. Exactly one of
// GroupID and UserID is set. CanDeploy is granted per project.
type AccessGrant struct {
	GroupID   string `json:"group_id,omitempty"`
	UserID    string `json:"user_id,omitempty"`
	Level     string `json:"level"`
	CanDeploy bool   `json:"can_deploy,omitempty"`
}

// Project is the persisted enrollment record.
type Project struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Kind         string       `json:"kind,omitempty"`
	HostID       string       `json:"host_id,omitempty"`
	HostInstall  *HostInstall `json:"host_install,omitempty"`
	CreatedAt    time.Time    `json:"created_at"`
	Keys         []apikey.Key `json:"keys"`
	LastReportAt *time.Time   `json:"last_report_at,omitempty"`
	// Access grants group and user access to this project. Admins bypass it.
	Access []AccessGrant `json:"access,omitempty"`

	// Report is the latest report, also stored in reports/<id>.json. History is
	// the in-memory tail of the samples table in orchestrator.db; HistoryTimes
	// is the matching collected_at for each entry.
	Report       *info.DeviceInfo     `json:"-"`
	History      []map[string]float64 `json:"-"`
	HistoryTimes []time.Time          `json:"-"`
	// LastOutage is the most recent transport outage the agent reported.
	LastOutage *info.Outage `json:"last_outage,omitempty"`

	// ProtectHintDismissed hides the "no Protect API key" prompt for this
	// deployment. Setting a key, or clearing one, resets it.
	ProtectHintDismissed bool `json:"protect_hint_dismissed,omitempty"`
}

// ProjectView is the safe external shape.
type ProjectView struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Kind         string               `json:"kind,omitempty"`
	HostID       string               `json:"host_id,omitempty"`
	HostInstall  *HostInstall         `json:"host_install,omitempty"`
	CreatedAt    time.Time            `json:"created_at"`
	Keys         []apikey.PublicKey   `json:"keys"`
	LastReportAt *time.Time           `json:"last_report_at,omitempty"`
	Access       []AccessGrant        `json:"access,omitempty"`
	Report       *info.DeviceInfo     `json:"report,omitempty"`
	History      []map[string]float64 `json:"-"`
	HistoryTimes []time.Time          `json:"-"`
	LastOutage   *info.Outage         `json:"last_outage,omitempty"`
}

type persisted struct {
	Schema   string     `json:"schema"`
	Projects []*Project `json:"projects"`
}

// Store owns the project registry and the latest report per project.
type Store struct {
	dir    string
	pepper []byte
	audit  *Audit
	db     *sql.DB
	opts   Options
	now    func() time.Time

	mu       sync.RWMutex
	projects map[string]*Project
	keyIndex map[string]string // key ID -> project ID

	// reportMu serializes report writers so a report can release the state lock
	// while it writes SQLite samples without racing another report.
	reportMu sync.Mutex
}

// Open loads the registry and every stored report.
func Open(dir string, pepper []byte, opts Options) (*Store, error) {
	if len(pepper) < 16 {
		return nil, fmt.Errorf("store: pepper must be at least 16 bytes")
	}
	if opts.KeyTTL <= 0 {
		opts.KeyTTL = defaultTTL
	}
	if opts.KeyRenewWindow <= 0 {
		opts.KeyRenewWindow = defaultRenewWindow
	}
	if opts.KeyRenewWindow >= opts.KeyTTL {
		return nil, fmt.Errorf("store: key renewal window (%s) must be shorter than the key TTL (%s)", opts.KeyRenewWindow, opts.KeyTTL)
	}
	if opts.MaxActiveKeys <= 0 {
		opts.MaxActiveKeys = defaultMaxKeys
	}
	if opts.MaxHistory <= 0 {
		opts.MaxHistory = defaultHistory
	}
	if opts.SampleRetention <= 0 {
		opts.SampleRetention = defaultRetention
	}
	if err := os.MkdirAll(filepath.Join(dir, "reports"), 0o700); err != nil {
		return nil, fmt.Errorf("store: create state dir: %w", err)
	}
	audit, err := openAudit(filepath.Join(dir, "audit.jsonl"), opts.AuditMaxBytes)
	if err != nil {
		return nil, err
	}
	db, err := openSamples(dir)
	if err != nil {
		audit.Close()
		return nil, err
	}
	s := &Store{
		dir:      dir,
		pepper:   pepper,
		audit:    audit,
		db:       db,
		opts:     opts,
		now:      time.Now,
		projects: make(map[string]*Project),
		keyIndex: make(map[string]string),
	}
	if err := s.load(); err != nil {
		db.Close()
		audit.Close()
		return nil, err
	}
	if err := s.migrateProjectIDs(); err != nil {
		db.Close()
		audit.Close()
		return nil, err
	}
	if err := s.loadSamples(); err != nil {
		db.Close()
		audit.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the sample database and the audit file.
func (s *Store) Close() error {
	return errors.Join(s.db.Close(), s.audit.Close())
}

func openSamples(dir string) (*sql.DB, error) {
	path := filepath.Join(dir, "orchestrator.db")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("store: create sample db: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("store: close sample db handle: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("store: sample db mode: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("store: open sample db: %w", err)
	}
	// One connection keeps writers serialized; the service has a handful of
	// readers and one report at a time.
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		`PRAGMA journal_mode = WAL`,
		`PRAGMA synchronous = NORMAL`,
		`PRAGMA busy_timeout = 5000`,
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("store: %s: %w", pragma, err)
		}
	}
	const schema = `
CREATE TABLE IF NOT EXISTS samples (
	project_id   TEXT    NOT NULL,
	collected_at INTEGER NOT NULL,
	metric       TEXT    NOT NULL,
	value        REAL    NOT NULL,
	PRIMARY KEY (project_id, metric, collected_at)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS samples_time ON samples(collected_at);`
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: create sample schema: %w", err)
	}
	return db, nil
}

func (s *Store) load() error {
	raw, err := os.ReadFile(filepath.Join(s.dir, "projects.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: read projects: %w", err)
	}
	var p persisted
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("store: parse projects: %w", err)
	}
	if p.Schema != projectsSchema {
		return fmt.Errorf("store: projects schema %q, want %q", p.Schema, projectsSchema)
	}
	for _, proj := range p.Projects {
		if proj == nil || proj.ID == "" {
			return fmt.Errorf("store: project with empty id")
		}
		s.projects[proj.ID] = proj
		for _, k := range proj.Keys {
			if k.ID == "" {
				return fmt.Errorf("store: project %s has a key with empty id", proj.ID)
			}
			if other, exists := s.keyIndex[k.ID]; exists && other != proj.ID {
				return fmt.Errorf("store: key %s is in two projects", k.ID)
			}
			s.keyIndex[k.ID] = proj.ID
		}
		if err := s.loadReport(proj); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) loadReport(proj *Project) error {
	raw, err := os.ReadFile(s.reportPath(proj.ID))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: read report %s: %w", proj.ID, err)
	}
	var d info.DeviceInfo
	if err := json.Unmarshal(raw, &d); err != nil {
		return fmt.Errorf("store: parse report %s: %w", proj.ID, err)
	}
	if err := d.Validate(); err != nil {
		return fmt.Errorf("store: validate report %s: %w", proj.ID, err)
	}
	proj.Report = &d
	return nil
}

// CreateProject creates a project and its first report key. The plaintext key
// is returned once and never stored.
func (s *Store) CreateProject(name, kind string, ttl time.Duration) (ProjectView, string, error) {
	name, err := cleanName(name)
	if err != nil {
		return ProjectView{}, "", err
	}
	kind, err = cleanKind(kind)
	if err != nil {
		return ProjectView{}, "", err
	}
	if ttl <= 0 {
		ttl = s.opts.KeyTTL
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, p := range s.projects {
		if strings.EqualFold(p.Name, name) {
			return ProjectView{}, "", fmt.Errorf("%w: project name already exists", ErrInvalid)
		}
	}
	id, err := newProjectID()
	if err != nil {
		return ProjectView{}, "", err
	}
	for s.projects[id] != nil {
		id, err = newProjectID()
		if err != nil {
			return ProjectView{}, "", err
		}
	}
	now := s.now().UTC()
	token, key, err := apikey.Generate(s.pepper, id, "default", []string{apikey.ScopeReport}, ttl, now)
	if err != nil {
		return ProjectView{}, "", err
	}
	proj := &Project{
		ID:        id,
		Name:      name,
		Kind:      kind,
		CreatedAt: now,
		Keys:      []apikey.Key{key},
	}
	s.projects[id] = proj
	s.keyIndex[key.ID] = id
	if err := s.saveLocked(); err != nil {
		delete(s.projects, id)
		delete(s.keyIndex, key.ID)
		return ProjectView{}, "", err
	}
	s.audit.Log("project_created", map[string]any{"project_id": id, "kind": kind, "key_id": key.ID})
	return proj.view(), token, nil
}

// AddKey adds another key to an existing project. An empty scope list means
// report:write.
func (s *Store) AddKey(projectID, name string, scopes []string, ttl time.Duration) (ProjectView, string, error) {
	name, err := cleanName(name)
	if err != nil {
		return ProjectView{}, "", err
	}
	if len(scopes) == 0 {
		scopes = []string{apikey.ScopeReport}
	}
	if len(scopes) > 1 {
		return ProjectView{}, "", fmt.Errorf("%w: a key carries exactly one scope", ErrInvalid)
	}
	for _, scope := range scopes {
		if !apikey.ValidScope(scope) {
			return ProjectView{}, "", fmt.Errorf("%w: unknown scope %q", ErrInvalid, scope)
		}
	}
	if ttl <= 0 {
		ttl = s.opts.KeyTTL
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	proj, ok := s.projects[projectID]
	if !ok {
		return ProjectView{}, "", ErrNotFound
	}
	now := s.now().UTC()
	if activeKeys(proj, now) >= s.opts.MaxActiveKeys {
		return ProjectView{}, "", ErrTooManyKeys
	}
	token, key, err := apikey.Generate(s.pepper, projectID, name, scopes, ttl, now)
	if err != nil {
		return ProjectView{}, "", err
	}
	proj.Keys = append(proj.Keys, key)
	s.keyIndex[key.ID] = projectID
	if err := s.saveLocked(); err != nil {
		proj.Keys = proj.Keys[:len(proj.Keys)-1]
		delete(s.keyIndex, key.ID)
		return ProjectView{}, "", err
	}
	s.audit.Log("key_created", map[string]any{
		"project_id": projectID, "key_id": key.ID, "name": name, "scopes": scopes,
	})
	return proj.view(), token, nil
}

// DeleteProject removes a project, its keys and its stored report. It is the
// escape hatch for an enrollment that was never completed, so it requires no
// report and no advertised capability. The removed keys stop working on the
// next request because keyIndex no longer names the project.
// SetProjectAccess replaces the project's group and user grants. Exactly one
// subject per grant and one grant per subject are enforced here.
func (s *Store) SetProjectAccess(id string, grants []AccessGrant) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[id]
	if !ok {
		return ErrNotFound
	}
	clean := make([]AccessGrant, 0, len(grants))
	seen := make(map[string]bool, len(grants))
	for _, g := range grants {
		g.GroupID = strings.TrimSpace(g.GroupID)
		g.UserID = strings.TrimSpace(g.UserID)
		g.Level = strings.TrimSpace(g.Level)
		if (g.GroupID == "") == (g.UserID == "") {
			return fmt.Errorf("store: grant must name exactly one group or user")
		}
		switch g.Level {
		case AccessView, AccessEdit, AccessDecommission:
		default:
			return fmt.Errorf("store: unknown access level %q", g.Level)
		}
		key := "g:" + g.GroupID
		if g.UserID != "" {
			key = "u:" + g.UserID
		}
		if seen[key] {
			return fmt.Errorf("store: duplicate grant for %s", key[2:])
		}
		seen[key] = true
		clean = append(clean, g)
	}
	old := p.Access
	p.Access = clean
	if err := s.saveLocked(); err != nil {
		p.Access = old
		return err
	}
	return nil
}

func (s *Store) DeleteProject(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	proj, ok := s.projects[id]
	if !ok {
		return ErrNotFound
	}

	path := s.reportPath(id)
	report, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return fmt.Errorf("store: read report: %w", readErr)
	}
	if readErr == nil {
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("store: remove report: %w", err)
		}
	}

	delete(s.projects, id)
	for _, k := range proj.Keys {
		delete(s.keyIndex, k.ID)
	}
	if err := s.saveLocked(); err != nil {
		s.projects[id] = proj
		for _, k := range proj.Keys {
			s.keyIndex[k.ID] = id
		}
		if readErr == nil {
			if werr := writeAtomic(path, report, 0o600); werr != nil {
				return fmt.Errorf("%w (restore report: %v)", err, werr)
			}
		}
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM samples WHERE project_id = ?`, id); err != nil {
		return fmt.Errorf("store: delete samples: %w", err)
	}
	if err := os.Remove(s.protectPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("store: delete protect settings: %w", err)
	}
	s.audit.Log("project_deleted", map[string]any{
		"project_id": id, "name": proj.Name, "kind": proj.Kind,
	})
	return nil
}

// RevokeKey revokes one key. Revoking twice is a no-op.
func (s *Store) RevokeKey(projectID, keyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	proj, ok := s.projects[projectID]
	if !ok {
		return ErrNotFound
	}
	key := findKey(proj, keyID)
	if key == nil {
		return ErrNotFound
	}
	if key.RevokedAt != nil {
		return nil
	}
	now := s.now().UTC()
	key.RevokedAt = &now
	if err := s.saveLocked(); err != nil {
		key.RevokedAt = nil
		return err
	}
	s.audit.Log("key_revoked", map[string]any{"project_id": projectID, "key_id": keyID})
	return nil
}

// DeleteKey removes a revoked key from the project's key list. Active keys
// must be revoked first, so this cannot silently cut off an agent.
func (s *Store) DeleteKey(projectID, keyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	proj, ok := s.projects[projectID]
	if !ok {
		return ErrNotFound
	}
	idx := -1
	for i := range proj.Keys {
		if proj.Keys[i].ID == keyID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrNotFound
	}
	if proj.Keys[idx].RevokedAt == nil {
		return fmt.Errorf("%w: only revoked keys can be deleted", ErrInvalid)
	}

	original := proj.Keys
	proj.Keys = append(append([]apikey.Key{}, original[:idx]...), original[idx+1:]...)
	delete(s.keyIndex, keyID)
	if err := s.saveLocked(); err != nil {
		proj.Keys = original
		s.keyIndex[keyID] = projectID
		return err
	}
	s.audit.Log("key_deleted", map[string]any{"project_id": projectID, "key_id": keyID})
	return nil
}

// RotateKey revokes keyID and issues a replacement with the same name and
// scopes in one write.
func (s *Store) RotateKey(projectID, keyID string, ttl time.Duration) (ProjectView, string, error) {
	if ttl <= 0 {
		ttl = s.opts.KeyTTL
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	proj, ok := s.projects[projectID]
	if !ok {
		return ProjectView{}, "", ErrNotFound
	}
	old := findKey(proj, keyID)
	if old == nil {
		return ProjectView{}, "", ErrNotFound
	}
	now := s.now().UTC()
	if activeKeysExcluding(proj, keyID, now) >= s.opts.MaxActiveKeys {
		return ProjectView{}, "", ErrTooManyKeys
	}
	token, key, err := apikey.Generate(s.pepper, projectID, old.Name, old.Scopes, ttl, now)
	if err != nil {
		return ProjectView{}, "", err
	}
	wasRevoked := old.RevokedAt
	if old.RevokedAt == nil {
		old.RevokedAt = &now
	}
	proj.Keys = append(proj.Keys, key)
	s.keyIndex[key.ID] = projectID
	if err := s.saveLocked(); err != nil {
		proj.Keys = proj.Keys[:len(proj.Keys)-1]
		delete(s.keyIndex, key.ID)
		old.RevokedAt = wasRevoked
		return ProjectView{}, "", err
	}
	s.audit.Log("key_rotated", map[string]any{
		"project_id": projectID, "old_key_id": keyID, "new_key_id": key.ID,
	})
	return proj.view(), token, nil
}

// Authenticate resolves a bearer token to a project and key, and requires the
// key to carry scope.
func (s *Store) Authenticate(token string, now time.Time, scope string) (ProjectView, apikey.PublicKey, error) {
	id, _, ok := apikey.Parse(token)
	if !ok {
		return ProjectView{}, apikey.PublicKey{}, ErrUnauthorized
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	projectID, ok := s.keyIndex[id]
	if !ok {
		return ProjectView{}, apikey.PublicKey{}, ErrUnauthorized
	}
	proj := s.projects[projectID]
	if proj == nil {
		return ProjectView{}, apikey.PublicKey{}, ErrUnauthorized
	}
	key := findKey(proj, id)
	if key == nil || !key.Verify(s.pepper, token) {
		return ProjectView{}, apikey.PublicKey{}, ErrUnauthorized
	}
	if err := key.Usable(now); err != nil {
		return ProjectView{}, apikey.PublicKey{}, ErrUnauthorized
	}
	if !key.HasScope(scope) {
		return ProjectView{}, apikey.PublicKey{}, ErrUnauthorized
	}
	return proj.view(), key.Public(), nil
}

// RecordReport validates the kind binding, stores the report, updates key use
// and appends numeric history.
func (s *Store) RecordReport(projectID, keyID string, d info.DeviceInfo, now time.Time) error {
	if d.CollectedAt.IsZero() {
		d.CollectedAt = now.UTC()
	}

	// Report writers are serialized so the state lock can be released while
	// SQLite work runs. Other readers and unrelated mutations can proceed.
	s.reportMu.Lock()
	defer s.reportMu.Unlock()

	s.mu.Lock()
	proj, ok := s.projects[projectID]
	if !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	if proj.Kind != "" && !strings.EqualFold(proj.Kind, d.Kind) {
		s.mu.Unlock()
		return ErrKindMismatch
	}
	key := findKey(proj, keyID)
	if key == nil {
		s.mu.Unlock()
		return ErrNotFound
	}
	if err := d.Validate(); err != nil {
		s.mu.Unlock()
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}

	at := now.UTC()
	collected := d.CollectedAt.UTC()
	prevReport, prevLast, prevUsed := proj.Report, proj.LastReportAt, key.LastUsedAt
	prevOutage, prevKind := proj.LastOutage, proj.Kind
	prevHistory, prevTimes := proj.History, proj.HistoryTimes
	if proj.Kind == "" {
		proj.Kind = d.Kind
	}
	latest := proj.Report == nil || !collected.Before(proj.Report.CollectedAt)
	if latest {
		stored := d
		stored.Samples = nil
		proj.Report = &stored
		proj.LastReportAt = &at
		if d.Outage != nil {
			proj.LastOutage = d.Outage
		}
	}
	key.LastUsedAt = &at
	samples := reportSamples(d)
	s.mu.Unlock()

	restore := func() {
		s.mu.Lock()
		proj.Report, proj.LastReportAt, key.LastUsedAt = prevReport, prevLast, prevUsed
		proj.LastOutage, proj.Kind = prevOutage, prevKind
		proj.History, proj.HistoryTimes = prevHistory, prevTimes
		s.mu.Unlock()
	}

	tx, err := s.db.Begin()
	if err != nil {
		restore()
		return fmt.Errorf("store: begin sample write: %w", err)
	}
	if err := s.insertSamples(tx, projectID, samples, at); err != nil {
		tx.Rollback()
		restore()
		return err
	}

	s.mu.Lock()
	if current, still := s.projects[projectID]; !still || current != proj {
		s.mu.Unlock()
		tx.Rollback()
		return ErrNotFound
	}
	if latest {
		if err := s.saveReportLocked(proj); err != nil {
			s.mu.Unlock()
			tx.Rollback()
			restore()
			return err
		}
	}
	if err := s.saveLocked(); err != nil {
		s.mu.Unlock()
		tx.Rollback()
		restore()
		return err
	}
	s.mu.Unlock()

	if err := tx.Commit(); err != nil {
		restore()
		return fmt.Errorf("store: commit samples: %w", err)
	}

	s.mu.Lock()
	if current, still := s.projects[projectID]; still && current == proj {
		for _, sample := range samples {
			proj.History, proj.HistoryTimes = appendHistory(
				proj.History, proj.HistoryTimes, sample.metrics, sample.at, s.opts.MaxHistory)
		}
	}
	s.mu.Unlock()
	return nil
}

func (s *Store) insertSamples(tx *sql.Tx, projectID string, samples []reportSample, received time.Time) error {
	stmt, err := tx.Prepare(`INSERT INTO samples (project_id, collected_at, metric, value)
VALUES (?, ?, ?, ?)
ON CONFLICT(project_id, metric, collected_at) DO UPDATE SET value = excluded.value`)
	if err != nil {
		return fmt.Errorf("store: prepare sample insert: %w", err)
	}
	defer stmt.Close()
	for _, sample := range samples {
		ts := sample.at.UnixNano()
		for metric, value := range sample.metrics {
			if _, err := stmt.Exec(projectID, ts, metric, value); err != nil {
				return fmt.Errorf("store: insert sample: %w", err)
			}
		}
	}
	cutoff := received.Add(-s.opts.SampleRetention).UnixNano()
	if _, err := tx.Exec(`DELETE FROM samples WHERE collected_at < ?`, cutoff); err != nil {
		return fmt.Errorf("store: prune samples: %w", err)
	}
	return nil
}

// Audit records a security event. Callers pass identifiers, never secrets.
func (s *Store) Audit(event string, fields map[string]any) { s.audit.Log(event, fields) }

// RenameProject changes the display name of an existing project. The project
// ID, keys and reports are unchanged.
func (s *Store) RenameProject(projectID, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	proj, ok := s.projects[projectID]
	if !ok {
		return ErrNotFound
	}
	for _, other := range s.projects {
		if other.ID != projectID && strings.EqualFold(other.Name, name) {
			return fmt.Errorf("%w: project name already exists", ErrInvalid)
		}
	}
	old := proj.Name
	proj.Name = name
	if err := s.saveLocked(); err != nil {
		proj.Name = old
		return err
	}
	s.audit.Log("project_renamed", map[string]any{
		"project_id": projectID, "old_name": old, "new_name": name,
	})
	return nil
}

func copyHostInstall(in *HostInstall) *HostInstall {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

// SetHostInstall records or clears the host-install metadata for a project.
func (s *Store) SetHostInstall(projectID string, install *HostInstall) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	proj, ok := s.projects[projectID]
	if !ok {
		return ErrNotFound
	}
	old := proj.HostInstall
	proj.HostInstall = copyHostInstall(install)
	if err := s.saveLocked(); err != nil {
		proj.HostInstall = old
		return err
	}
	return nil
}

// SetHost assigns or clears the host of a deployment. An empty host is valid
// for manually imported deployments.
func (s *Store) SetHost(projectID, hostID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	proj, ok := s.projects[projectID]
	if !ok {
		return ErrNotFound
	}
	if hostID != "" {
		host, ok := s.projects[hostID]
		if !ok || host.Kind != "diy-host" {
			return fmt.Errorf("%w: host not found", ErrInvalid)
		}
	}
	old := proj.HostID
	proj.HostID = hostID
	if err := s.saveLocked(); err != nil {
		proj.HostID = old
		return err
	}
	return nil
}

// KeyRenewWindow is the window before expiry in which a key is extended.
func (s *Store) KeyRenewWindow() time.Duration { return s.opts.KeyRenewWindow }

// MaybeRenewExpiry extends a key's expiry when it is within the renewal
// window. The key value does not change. It returns the current expiry and
// whether it changed.
func (s *Store) MaybeRenewExpiry(projectID, keyID string, now time.Time) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	proj, ok := s.projects[projectID]
	if !ok {
		return time.Time{}, false
	}
	key := findKey(proj, keyID)
	if key == nil || key.RevokedAt != nil || key.ExpiresAt == nil {
		return time.Time{}, false
	}
	if now.Add(s.opts.KeyRenewWindow).Before(*key.ExpiresAt) {
		return *key.ExpiresAt, false
	}
	if now.After(*key.ExpiresAt) {
		return *key.ExpiresAt, false
	}
	renewFor := s.opts.KeyTTL
	if lifetime := key.ExpiresAt.Sub(key.CreatedAt); lifetime > 0 && lifetime < renewFor {
		renewFor = lifetime
	}
	newExpiry := now.Add(renewFor)
	if !newExpiry.After(*key.ExpiresAt) {
		return *key.ExpiresAt, false
	}
	old := *key.ExpiresAt
	key.ExpiresAt = &newExpiry
	if err := s.saveLocked(); err != nil {
		key.ExpiresAt = &old
		log.Printf("store: persist key renewal: %v", err)
		return old, false
	}
	s.audit.Log("key_renewed", map[string]any{
		"project_id": projectID, "key_id": keyID,
		"old_expires_at": old, "new_expires_at": newExpiry,
	})
	return newExpiry, true
}

// Snapshot returns a sorted, safe copy for rendering.
func (s *Store) Snapshot() []ProjectView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ProjectView, 0, len(s.projects))
	for _, p := range s.projects {
		out = append(out, p.view())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns one project view.
func (s *Store) Get(id string) (ProjectView, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.projects[id]
	if !ok {
		return ProjectView{}, false
	}
	return p.view(), true
}

func (s *Store) saveLocked() error {
	p := persisted{Schema: projectsSchema, Projects: make([]*Project, 0, len(s.projects))}
	for _, proj := range s.projects {
		p.Projects = append(p.Projects, proj)
	}
	sort.Slice(p.Projects, func(i, j int) bool { return p.Projects[i].Name < p.Projects[j].Name })
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("store: encode projects: %w", err)
	}
	if err := writeAtomic(filepath.Join(s.dir, "projects.json"), data, 0o600); err != nil {
		return fmt.Errorf("store: write projects: %w", err)
	}
	return nil
}

func (s *Store) saveReportLocked(proj *Project) error {
	if proj.Report == nil {
		return nil
	}
	data, err := json.MarshalIndent(proj.Report, "", "  ")
	if err != nil {
		return fmt.Errorf("store: encode report: %w", err)
	}
	if err := writeAtomic(s.reportPath(proj.ID), data, 0o600); err != nil {
		return fmt.Errorf("store: write report: %w", err)
	}
	return nil
}

// migrateProjectIDs rewrites IDs created before the prj_ prefix was dropped.
// It runs before samples are loaded and is idempotent: after a successful save
// no project carries the prefix, so the next start is a no-op.
func (s *Store) migrateProjectIDs() error {
	type reportMove struct{ oldPath, newPath string }

	var moves []reportMove
	migrated := 0
	for _, proj := range s.projects {
		oldID := proj.ID
		newID := strings.TrimPrefix(oldID, legacyIDPrefix)
		if newID == "" {
			return fmt.Errorf("store: project with empty id after stripping %q", legacyIDPrefix)
		}
		if newID != oldID {
			if _, exists := s.projects[newID]; exists {
				return fmt.Errorf("store: cannot migrate project %s: %s already exists", oldID, newID)
			}
			oldPath := s.reportPath(oldID)
			newPath := s.reportPath(newID)
			if err := copyReportFile(oldPath, newPath); err != nil {
				return err
			}
			if _, err := s.db.Exec(`UPDATE samples SET project_id = ? WHERE project_id = ?`, newID, oldID); err != nil {
				return fmt.Errorf("store: migrate samples for %s: %w", oldID, err)
			}
			delete(s.projects, oldID)
			proj.ID = newID
			s.projects[newID] = proj
			moves = append(moves, reportMove{oldPath: oldPath, newPath: newPath})
			migrated++
		}
		for i := range proj.Keys {
			if strings.HasPrefix(proj.Keys[i].ProjectID, legacyIDPrefix) {
				proj.Keys[i].ProjectID = strings.TrimPrefix(proj.Keys[i].ProjectID, legacyIDPrefix)
				migrated++
			}
			s.keyIndex[proj.Keys[i].ID] = proj.ID
		}
	}
	if migrated == 0 {
		return nil
	}
	if err := s.saveLocked(); err != nil {
		return fmt.Errorf("store: save migrated ids: %w", err)
	}
	for _, m := range moves {
		if err := os.Remove(m.oldPath); err != nil && !os.IsNotExist(err) {
			log.Printf("store: remove pre-migration report %s: %v", m.oldPath, err)
		}
	}
	s.audit.Log("project_ids_migrated", map[string]any{"count": migrated})
	return nil
}

func copyReportFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: read report %s: %w", src, err)
	}
	if err := writeAtomic(dst, data, 0o600); err != nil {
		return fmt.Errorf("store: write report %s: %w", dst, err)
	}
	return nil
}

func (s *Store) loadSamples() error {
	for _, proj := range s.projects {
		history, times, err := s.queryHistory(proj.ID, s.opts.MaxHistory)
		if err != nil {
			return fmt.Errorf("store: load samples for %s: %w", proj.ID, err)
		}
		proj.History, proj.HistoryTimes = history, times
	}
	return nil
}

// queryHistory returns the newest limit timestamps, oldest first, with every
// metric recorded at each timestamp. The window function keeps the limit
// per timestamp rather than per row, so a sample set stays aligned.
func (s *Store) queryHistory(projectID string, limit int) ([]map[string]float64, []time.Time, error) {
	if limit <= 0 {
		return nil, nil, nil
	}
	rows, err := s.db.Query(`
SELECT collected_at, metric, value FROM (
	SELECT collected_at, metric, value,
	       dense_rank() OVER (ORDER BY collected_at DESC) AS rn
	FROM samples WHERE project_id = ?
) WHERE rn <= ? ORDER BY collected_at ASC`, projectID, limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var order []int64
	byTime := make(map[int64]map[string]float64)
	for rows.Next() {
		var ts int64
		var metric string
		var value float64
		if err := rows.Scan(&ts, &metric, &value); err != nil {
			return nil, nil, err
		}
		sample := byTime[ts]
		if sample == nil {
			sample = make(map[string]float64)
			byTime[ts] = sample
			order = append(order, ts)
		}
		sample[metric] = value
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	out := make([]map[string]float64, 0, len(order))
	times := make([]time.Time, 0, len(order))
	for _, ts := range order {
		out = append(out, byTime[ts])
		times = append(times, time.Unix(0, ts).UTC())
	}
	return out, times, nil
}

func appendHistory(history []map[string]float64, times []time.Time, sample map[string]float64, at time.Time, max int) ([]map[string]float64, []time.Time) {
	for i := range times {
		if times[i].Equal(at) {
			history[i] = sample
			return history, times
		}
	}
	idx := len(times)
	for idx > 0 && times[idx-1].After(at) {
		idx--
	}
	history = append(history, nil)
	copy(history[idx+1:], history[idx:])
	history[idx] = sample
	times = append(times, time.Time{})
	copy(times[idx+1:], times[idx:])
	times[idx] = at
	if max > 0 && len(history) > max {
		history = history[len(history)-max:]
		times = times[len(times)-max:]
	}
	return history, times
}

func (s *Store) reportPath(id string) string {
	return filepath.Join(s.dir, "reports", id+".json")
}

func (p *Project) view() ProjectView {
	keys := make([]apikey.PublicKey, 0, len(p.Keys))
	for _, k := range p.Keys {
		keys = append(keys, k.Public())
	}
	kind := p.Kind
	if kind == "" && p.Report != nil {
		kind = p.Report.Kind
	}
	history := make([]map[string]float64, len(p.History))
	for i, m := range p.History {
		cp := make(map[string]float64, len(m))
		for k, v := range m {
			cp[k] = v
		}
		history[i] = cp
	}
	times := append([]time.Time(nil), p.HistoryTimes...)
	var outage *info.Outage
	if p.LastOutage != nil {
		cp := *p.LastOutage
		outage = &cp
	}
	return ProjectView{
		ID:           p.ID,
		Name:         p.Name,
		Kind:         kind,
		HostID:       p.HostID,
		HostInstall:  copyHostInstall(p.HostInstall),
		CreatedAt:    p.CreatedAt,
		Keys:         keys,
		LastReportAt: p.LastReportAt,
		Access:       append([]AccessGrant(nil), p.Access...),
		Report:       p.Report,
		History:      history,
		HistoryTimes: times,
		LastOutage:   outage,
	}
}

func findKey(proj *Project, id string) *apikey.Key {
	for i := range proj.Keys {
		if proj.Keys[i].ID == id {
			return &proj.Keys[i]
		}
	}
	return nil
}

func activeKeys(proj *Project, now time.Time) int {
	return activeKeysExcluding(proj, "", now)
}

func activeKeysExcluding(proj *Project, except string, now time.Time) int {
	n := 0
	for i := range proj.Keys {
		k := &proj.Keys[i]
		if k.ID == except {
			continue
		}
		if k.RevokedAt == nil && (k.ExpiresAt == nil || now.Before(*k.ExpiresAt)) {
			n++
		}
	}
	return n
}

func newProjectID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("store: generate project id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func cleanName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 64 {
		return "", fmt.Errorf("%w: name must be 1 to 64 characters", ErrInvalid)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: name contains a control character", ErrInvalid)
		}
	}
	return s, nil
}

func cleanKind(s string) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return "", nil
	}
	if len(s) > 32 {
		return "", fmt.Errorf("%w: kind must be at most 32 characters", ErrInvalid)
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '.' {
			return "", fmt.Errorf("%w: kind may contain a-z, 0-9, dot and dash", ErrInvalid)
		}
	}
	return s, nil
}

func numericMetrics(d info.DeviceInfo) map[string]float64 {
	metrics := make(map[string]float64, len(d.Metrics))
	for _, metric := range d.Metrics {
		if v, ok := info.Number(metric.Value); ok {
			metrics[metric.Key] = v
		}
	}
	return metrics
}

type reportSample struct {
	at      time.Time
	metrics map[string]float64
}

// reportSamples returns the buffered samples plus the current report, ordered
// oldest first. The current report wins if it shares a timestamp with a
// buffered sample because it is appended last and appendHistory replaces by
// timestamp.
func reportSamples(d info.DeviceInfo) []reportSample {
	out := make([]reportSample, 0, len(d.Samples)+1)
	for _, sample := range d.Samples {
		metrics := make(map[string]float64, len(sample.Metrics))
		for key, value := range sample.Metrics {
			metrics[key] = value
		}
		out = append(out, reportSample{at: sample.CollectedAt.UTC(), metrics: metrics})
	}
	out = append(out, reportSample{at: d.CollectedAt.UTC(), metrics: numericMetrics(d)})
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
