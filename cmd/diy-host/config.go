package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// ConfigPath names the diy-host env file. It is the only environment setting
// that is not part of the file.
const ConfigPath = "DIY_HOST_CONFIG"

type config struct {
	Endpoint       string
	ReportKey      string
	ControlKey     string
	Interval       time.Duration
	StateDir       string
	Hostname       string
	Version        string
	CAFile         string
	AllowPlaintext bool
}

var knownHostKeys = map[string]bool{
	ConfigPath: true,

	"DIY_HOST_ENDPOINT":            true,
	"DIY_ORCHESTRATOR_ENDPOINT":    true,
	"DIY_HOST_REPORT_KEY":          true,
	"DIY_ORCHESTRATOR_KEY":         true,
	"DIY_HOST_CONTROL_KEY":         true,
	"DIY_ORCHESTRATOR_CONTROL_KEY": true,
	"DIY_HOST_INTERVAL":            true,
	"DIY_ORCHESTRATOR_INTERVAL":    true,
	"DIY_HOST_STATE_DIR":           true,
	"DIY_HOST_HOSTNAME":            true,
	"DIY_HOST_VERSION":             true,
	"DIY_HOST_CA":                  true,
	"DIY_ORCHESTRATOR_CA":          true,
	"DIY_HOST_ALLOW_PLAINTEXT":     true,
}

func loadConfig() (config, error) {
	values, path, err := loadEnvFile()
	if err != nil {
		return config{}, err
	}
	if path != "" {
		// The file is authoritative and the keys must not be inherited by
		// installers or the self-update exec. They are read into this struct.
		for _, key := range []string{
			"DIY_ORCHESTRATOR_KEY", "DIY_ORCHESTRATOR_CONTROL_KEY",
			"DIY_HOST_REPORT_KEY", "DIY_HOST_CONTROL_KEY",
		} {
			_ = os.Unsetenv(key)
		}
	}
	get := func(keys ...string) string {
		for _, key := range keys {
			if value, ok := values[key]; ok {
				return strings.TrimSpace(value)
			}
			// A loaded file is authoritative. Without one, inherited values
			// are the only source, which keeps a one-off manual run possible.
			if path == "" {
				if value, ok := os.LookupEnv(key); ok {
					return strings.TrimSpace(value)
				}
			}
		}
		return ""
	}

	cfg := config{
		Endpoint:       get("DIY_HOST_ENDPOINT", "DIY_ORCHESTRATOR_ENDPOINT"),
		ReportKey:      get("DIY_HOST_REPORT_KEY", "DIY_ORCHESTRATOR_KEY"),
		ControlKey:     get("DIY_HOST_CONTROL_KEY", "DIY_ORCHESTRATOR_CONTROL_KEY"),
		StateDir:       get("DIY_HOST_STATE_DIR"),
		Hostname:       get("DIY_HOST_HOSTNAME"),
		Version:        get("DIY_HOST_VERSION"),
		CAFile:         get("DIY_HOST_CA", "DIY_ORCHESTRATOR_CA"),
		AllowPlaintext: envTrue(get("DIY_HOST_ALLOW_PLAINTEXT")),
	}
	if cfg.StateDir == "" {
		cfg.StateDir = defaultStateDir()
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	rawInterval := get("DIY_HOST_INTERVAL", "DIY_ORCHESTRATOR_INTERVAL")
	if rawInterval == "" {
		cfg.Interval = 5 * time.Second
	} else {
		cfg.Interval, err = parseInterval(rawInterval)
		if err != nil {
			return config{}, fmt.Errorf("DIY_HOST_INTERVAL: %w", err)
		}
	}
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return config{}, errors.New("DIY_HOST_ENDPOINT is required")
	}
	if strings.TrimSpace(cfg.ReportKey) == "" {
		return config{}, errors.New("DIY_HOST_REPORT_KEY is required")
	}
	if cfg.Interval <= 0 {
		return config{}, fmt.Errorf("DIY_HOST_INTERVAL must be positive, got %s", cfg.Interval)
	}
	return cfg, nil
}

func loadEnvFile() (map[string]string, string, error) {
	path := strings.TrimSpace(os.Getenv(ConfigPath))
	explicit := path != ""
	if path == "" {
		for _, candidate := range []string{"/etc/diy-host/env", ".env"} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				path = candidate
				break
			}
		}
	}
	if path == "" {
		return nil, "", nil
	}
	info, err := os.Stat(path)
	if err != nil {
		if explicit {
			return nil, "", fmt.Errorf("read %s: %w", path, err)
		}
		return nil, "", nil
	}
	if info.IsDir() {
		return nil, "", fmt.Errorf("%s is a directory", path)
	}
	values, err := parseEnvFile(path)
	if err != nil {
		return nil, "", err
	}
	return values, path, nil
}

func parseEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	values := make(map[string]string)
	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, raw, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: expected KEY=VALUE", path, lineNo)
		}
		key = strings.TrimSpace(key)
		if !validEnvKey(key) {
			return nil, fmt.Errorf("%s:%d: invalid key %q", path, lineNo, key)
		}
		if (strings.HasPrefix(key, "DIY_HOST_") || strings.HasPrefix(key, "DIY_ORCHESTRATOR_")) && !knownHostKeys[key] {
			return nil, fmt.Errorf("%s:%d: unknown key %q", path, lineNo, key)
		}
		if _, duplicate := values[key]; duplicate {
			return nil, fmt.Errorf("%s:%d: duplicate key %q", path, lineNo, key)
		}
		value, err := envValue(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
		values[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func envValue(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if raw[0] == '"' {
		if len(raw) < 2 || raw[len(raw)-1] != '"' {
			return "", errors.New("unterminated double-quoted value")
		}
		value, err := strconv.Unquote(raw)
		if err != nil {
			return "", err
		}
		return value, nil
	}
	if raw[0] == '\'' {
		if len(raw) < 2 || raw[len(raw)-1] != '\'' {
			return "", errors.New("unterminated single-quoted value")
		}
		return raw[1 : len(raw)-1], nil
	}
	return raw, nil
}

func validEnvKey(key string) bool {
	if key == "" || (key[0] >= '0' && key[0] <= '9') {
		return false
	}
	for _, r := range key {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			continue
		}
		return false
	}
	return true
}

func envTrue(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
