// Package integrationprefs persists the operator's integration enable state
// outside the process so a restart keeps what Settings changed.
package integrationprefs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Schema is the preferences file contract.
const Schema = "diy.orchestrator.integrations/v1"

type file struct {
	Schema   string   `json:"schema"`
	Disabled []string `json:"disabled"`
}

// Load returns the disabled kinds. exists is false when the file is absent,
// which lets the caller seed it from flags on first run. A malformed file is
// an error, never a silent default.
func Load(path string) (disabled []string, exists bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read integration preferences: %w", err)
	}
	var f file
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, true, fmt.Errorf("parse %s: %w", path, err)
	}
	if f.Schema != Schema {
		return nil, true, fmt.Errorf("%s: schema %q is not %q", path, f.Schema, Schema)
	}
	return normalize(f.Disabled), true, nil
}

// Save writes the disabled kinds atomically with mode 0600.
func Save(path string, disabled []string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create integration preferences dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".integrations-*.tmp")
	if err != nil {
		return fmt.Errorf("create integration preferences: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod integration preferences: %w", err)
	}
	enc := json.NewEncoder(tmp)
	enc.SetIndent("", "  ")
	if err := enc.Encode(file{Schema: Schema, Disabled: normalize(disabled)}); err != nil {
		tmp.Close()
		return fmt.Errorf("write integration preferences: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync integration preferences: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close integration preferences: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("replace integration preferences: %w", err)
	}
	return nil
}

func normalize(kinds []string) []string {
	seen := make(map[string]bool, len(kinds))
	out := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		kind = strings.TrimSpace(kind)
		if kind == "" || seen[kind] {
			continue
		}
		seen[kind] = true
		out = append(out, kind)
	}
	sort.Strings(out)
	return out
}
