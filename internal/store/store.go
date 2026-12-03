package store

import (
	"crypto/rand"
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
)

const (
	projectsSchema     = "diy.orchestrator.projects/v1"
	defaultTTL         = 90 * 24 * time.Hour
	defaultRenewWindow = 30 * 24 * time.Hour
	defaultMaxKeys     = 5
	defaultHistory     = 40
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
	MaxHistory     int
}

// Project is the persisted enrollment record.
type Project struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Kind         string       `json:"kind,omitempty"`
	CreatedAt    time.Time    `json:"created_at"`
	Keys         []apikey.Key `json:"keys"`
	LastReportAt *time.Time   `json:"last_report_at,omitempty"`

	// Report and History are kept in memory and in reports/<id>.json, not in
	// projects.json.
	Report  *info.DeviceInfo     `json:"-"`
	History []map[string]float64 `json:"-"`
}

// ProjectView is the safe external shape.
type ProjectView struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Kind         string               `json:"kind,omitempty"`
	CreatedAt    time.Time            `json:"created_at"`
	Keys         []apikey.PublicKey   `json:"keys"`
	LastReportAt *time.Time           `json:"last_report_at,omitempty"`
	Report       *info.DeviceInfo     `json:"report,omitempty"`
	History      []map[string]float64 `json:"-"`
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
	opts   Options
	now    func() time.Time

	mu       sync.RWMutex
	projects map[string]*Project
	keyIndex map[string]string // key ID -> project ID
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
	if err := os.MkdirAll(filepath.Join(dir, "reports"), 0o700); err != nil {
		return nil, fmt.Errorf("store: create state dir: %w", err)
	}
	audit, err := openAudit(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		return nil, err
	}
	s := &Store{
		dir:      dir,
		pepper:   pepper,
		audit:    audit,
		opts:     opts,
		now:      time.Now,
		projects: make(map[string]*Project),
		keyIndex: make(map[string]string),
	}
	if err := s.load(); err != nil {
		audit.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the audit file.
func (s *Store) Close() error { return s.audit.Close() }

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

	s.mu.Lock()
	defer s.mu.Unlock()

	proj, ok := s.projects[projectID]
	if !ok {
		return ErrNotFound
	}
	if proj.Kind != "" && !strings.EqualFold(proj.Kind, d.Kind) {
		return ErrKindMismatch
	}
	key := findKey(proj, keyID)
	if key == nil {
		return ErrNotFound
	}
	if err := d.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}

	at := now.UTC()
	proj.Report = &d
	proj.LastReportAt = &at
	key.LastUsedAt = &at
	proj.History = append(proj.History, numericMetrics(d))
	if len(proj.History) > s.opts.MaxHistory {
		proj.History = proj.History[len(proj.History)-s.opts.MaxHistory:]
	}

	if err := s.saveReportLocked(proj); err != nil {
		return err
	}
	if err := s.saveLocked(); err != nil {
		return err
	}
	s.audit.Log("report_accepted", map[string]any{
		"project_id": projectID, "key_id": keyID, "kind": d.Kind,
		"instance_id": d.Instance.ID,
	})
	return nil
}

// Audit records a security event. Callers pass identifiers, never secrets.
func (s *Store) Audit(event string, fields map[string]any) { s.audit.Log(event, fields) }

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
	newExpiry := now.Add(s.opts.KeyTTL)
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
	return ProjectView{
		ID:           p.ID,
		Name:         p.Name,
		Kind:         kind,
		CreatedAt:    p.CreatedAt,
		Keys:         keys,
		LastReportAt: p.LastReportAt,
		Report:       p.Report,
		History:      history,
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
	return "prj_" + hex.EncodeToString(b), nil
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
	m := make(map[string]float64, len(d.Metrics))
	for _, metric := range d.Metrics {
		if v, ok := info.Number(metric.Value); ok {
			m[metric.Key] = v
		}
	}
	return m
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
