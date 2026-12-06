package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ProtectSettings is the optional Protect integration config for a deployment.
// The API key is stored on disk (0600) because names are refreshed periodically;
// it is never returned by the admin API or rendered back into a form.
type ProtectSettings struct {
	APIKey   string `json:"api_key"`
	Host     string `json:"host,omitempty"`
	Insecure bool   `json:"insecure"`
}

func (s *Store) protectPath(projectID string) string {
	return filepath.Join(s.dir, "protect", projectID+".json")
}

// Protect returns the settings and whether a key is configured.
func (s *Store) Protect(projectID string) (ProtectSettings, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.projects[projectID]; !ok {
		return ProtectSettings{}, false, ErrNotFound
	}
	raw, err := os.ReadFile(s.protectPath(projectID))
	if errors.Is(err, os.ErrNotExist) {
		return ProtectSettings{}, false, nil
	}
	if err != nil {
		return ProtectSettings{}, false, fmt.Errorf("store: read protect settings: %w", err)
	}
	var settings ProtectSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return ProtectSettings{}, false, fmt.Errorf("store: parse protect settings: %w", err)
	}
	return settings, settings.APIKey != "", nil
}

// SetProtect stores the console API key and TLS choice.
func (s *Store) SetProtect(projectID string, settings ProtectSettings) error {
	settings.APIKey = strings.TrimSpace(settings.APIKey)
	if settings.APIKey == "" {
		return fmt.Errorf("%w: protect API key must not be empty", ErrInvalid)
	}
	if len(settings.APIKey) > 512 {
		return fmt.Errorf("%w: protect API key is too long", ErrInvalid)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[projectID]; !ok {
		return ErrNotFound
	}
	if err := os.MkdirAll(filepath.Join(s.dir, "protect"), 0o700); err != nil {
		return fmt.Errorf("store: create protect dir: %w", err)
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("store: encode protect settings: %w", err)
	}
	if err := writeAtomic(s.protectPath(projectID), data, 0o600); err != nil {
		return fmt.Errorf("store: write protect settings: %w", err)
	}
	if proj := s.projects[projectID]; proj.ProtectHintDismissed {
		proj.ProtectHintDismissed = false
		if err := s.saveLocked(); err != nil {
			return fmt.Errorf("store: clear protect hint: %w", err)
		}
	}
	s.audit.Log("protect_key_set", map[string]any{"project_id": projectID, "insecure": settings.Insecure})
	return nil
}

// ClearProtect removes the console API key. It is idempotent.
func (s *Store) ClearProtect(projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.projects[projectID]; !ok {
		return ErrNotFound
	}
	if err := os.Remove(s.protectPath(projectID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("store: remove protect settings: %w", err)
	}
	if proj := s.projects[projectID]; proj.ProtectHintDismissed {
		proj.ProtectHintDismissed = false
		if err := s.saveLocked(); err != nil {
			return fmt.Errorf("store: clear protect hint: %w", err)
		}
	}
	s.audit.Log("protect_key_cleared", map[string]any{"project_id": projectID})
	return nil
}

// ProtectHintDismissed reports whether the operator chose not to be reminded
// about the missing Protect key on this deployment.
func (s *Store) ProtectHintDismissed(projectID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	proj, ok := s.projects[projectID]
	return ok && proj.ProtectHintDismissed
}

// SetProtectHintDismissed persists the operator's choice for this deployment.
func (s *Store) SetProtectHintDismissed(projectID string, dismissed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	proj, ok := s.projects[projectID]
	if !ok {
		return ErrNotFound
	}
	if proj.ProtectHintDismissed == dismissed {
		return nil
	}
	proj.ProtectHintDismissed = dismissed
	if err := s.saveLocked(); err != nil {
		proj.ProtectHintDismissed = !dismissed
		return fmt.Errorf("store: save protect hint: %w", err)
	}
	return nil
}
