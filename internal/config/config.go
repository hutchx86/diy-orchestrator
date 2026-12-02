// Package config loads the orchestrator target list and resolves secrets from
// the environment. Tokens never live in the config file.
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// SchemaV1 is the target document identifier.
const SchemaV1 = "diy.orchestrator.targets/v1"

// DefaultPollInterval is used when the document omits one.
const DefaultPollInterval = 15 * time.Second

// Config is the on-disk target document.
type Config struct {
	Schema              string   `json:"schema"`
	PollIntervalSeconds int      `json:"poll_interval_seconds"`
	Targets             []Target `json:"targets"`
}

// Target is one daemon the orchestrator polls.
type Target struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	TokenEnv string `json:"token_env"`
	CASHA256 string `json:"ca_sha256"`
}

// Load reads and validates a target document.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var c Config
	if err := decode(raw, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks the document before any network call.
func (c *Config) Validate() error {
	if c.Schema != "" && c.Schema != SchemaV1 {
		return fmt.Errorf("schema: got %q, want %q", c.Schema, SchemaV1)
	}
	if len(c.Targets) == 0 {
		return fmt.Errorf("targets: at least one target is required")
	}
	seen := make(map[string]bool, len(c.Targets))
	for i := range c.Targets {
		t := &c.Targets[i]
		if t.Name == "" {
			return fmt.Errorf("targets[%d].name is empty", i)
		}
		if seen[t.Name] {
			return fmt.Errorf("targets[%d].name %q is duplicated", i, t.Name)
		}
		seen[t.Name] = true
		if t.Kind == "" {
			return fmt.Errorf("targets[%d].kind is empty", i)
		}
		u, err := url.Parse(t.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("targets[%d].url %q is not an http(s) URL", i, t.URL)
		}
		if t.CASHA256 != "" && !validPin(t.CASHA256) {
			return fmt.Errorf("targets[%d].ca_sha256 is not a SHA-256 hex digest", i)
		}
	}
	return nil
}

func decode(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func validPin(p string) bool {
	p = strings.ToLower(strings.TrimSpace(p))
	p = strings.TrimPrefix(p, "sha256:")
	p = strings.NewReplacer(":", "", " ", "").Replace(p)
	if len(p) != 64 {
		return false
	}
	for _, r := range p {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// Interval returns the poll interval, defaulted and floored at one second.
func (c *Config) Interval() time.Duration {
	if c.PollIntervalSeconds <= 0 {
		return DefaultPollInterval
	}
	d := time.Duration(c.PollIntervalSeconds) * time.Second
	if d < time.Second {
		return time.Second
	}
	return d
}

// Token returns the bearer token for the target, or an empty string.
func (t Target) Token() string {
	if t.TokenEnv == "" {
		return ""
	}
	return os.Getenv(t.TokenEnv)
}

// InfoURL is the uniform endpoint for this target.
func (t Target) InfoURL() string {
	return strings.TrimRight(t.URL, "/") + "/api/v1/info"
}
