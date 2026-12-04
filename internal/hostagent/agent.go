// Package hostagent implements the diy-host monitoring report and the control
// command poller.
package hostagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/info"
)

const (
	maxRememberedCommands = 128
	maxResponseBytes      = 1 << 20
)

var (
	unitNamePattern     = regexp.MustCompile(`^aiport-instance-[A-Za-z0-9_-]+\.service$`)
	instanceNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,12}$`)
)

func runSystemctl(ctx context.Context, args ...string) error {
	return exec.CommandContext(ctx, "systemctl", args...).Run()
}

// Config is the runtime configuration for one host agent.
type Config struct {
	Endpoint        string
	ReportKey       string
	ControlKey      string
	Hostname        string
	Version         string
	Address         string
	Interval        time.Duration
	ControlInterval time.Duration
	StateDir        string
	MaxBackoff      time.Duration

	HTTPClient *http.Client
	Collector  *Collector
	Logger     *log.Logger
	Now        func() time.Time
}

// Agent reports host statistics and executes typed control commands.
type Agent struct {
	endpoint     string
	reportURL    string
	commandsURL  string
	reportKey    string
	controlKey   string
	hostname     string
	version      string
	address      string
	stateDir     string
	systemRoot   string
	runSystemctl func(context.Context, ...string) error
	interval     time.Duration
	control      time.Duration
	maxBackoff   time.Duration

	client    *http.Client
	collector *Collector
	logger    *log.Logger
	now       func() time.Time
	outage    *outageTracker

	done        map[string]commandResult
	order       []string
	updatedPath string
}

type command struct {
	ID     string         `json:"id"`
	Action string         `json:"action"`
	Params map[string]any `json:"params,omitempty"`
}

type commandResult struct {
	Status string         `json:"status"`
	Result map[string]any `json:"result,omitempty"`
	Error  string         `json:"error,omitempty"`
}

// New validates the configuration and builds an agent.
func New(cfg Config) (*Agent, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("endpoint: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("endpoint: scheme must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, errors.New("endpoint: host is empty")
	}
	if u.User != nil {
		return nil, errors.New("endpoint: must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("endpoint: must not contain a query or fragment")
	}
	if strings.TrimSpace(cfg.ReportKey) == "" {
		return nil, errors.New("report key is required")
	}
	if strings.TrimSpace(cfg.Hostname) == "" {
		return nil, errors.New("hostname is required")
	}

	interval := cfg.Interval
	if interval <= 0 {
		interval = 30 * time.Second
	}
	controlInterval := cfg.ControlInterval
	if controlInterval <= 0 {
		controlInterval = 5 * time.Second
	}
	maxBackoff := cfg.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = 5 * time.Minute
	}
	version := cfg.Version
	if version == "" {
		version = "dev"
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	collector := cfg.Collector
	if collector == nil {
		collector = NewCollector()
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}

	outage, err := newOutageTracker(cfg.StateDir, logger)
	if err != nil {
		return nil, fmt.Errorf("outage state: %w", err)
	}

	return &Agent{
		endpoint:     endpoint,
		reportURL:    endpoint + "/api/v1/report",
		commandsURL:  endpoint + "/api/v1/commands",
		reportKey:    strings.TrimSpace(cfg.ReportKey),
		controlKey:   strings.TrimSpace(cfg.ControlKey),
		hostname:     strings.TrimSpace(cfg.Hostname),
		version:      version,
		address:      cfg.Address,
		stateDir:     cfg.StateDir,
		systemRoot:   "/",
		runSystemctl: runSystemctl,
		interval:     interval,
		control:      controlInterval,
		maxBackoff:   maxBackoff,
		client:       client,
		collector:    collector,
		logger:       logger,
		now:          now,
		outage:       outage,
		done:         make(map[string]commandResult),
	}, nil
}

// Run reports and polls until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	if ctx.Err() != nil {
		return nil
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		a.reportLoop(ctx)
	}()
	if a.controlKey != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.controlLoop(ctx)
		}()
	}
	<-ctx.Done()
	wg.Wait()
	return nil
}

func (a *Agent) reportLoop(ctx context.Context) {
	failures := 0
	for {
		err := a.reportOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		var delay time.Duration
		if err == nil {
			failures = 0
			delay = a.interval
		} else {
			failures++
			delay = backoff(a.interval, failures, a.maxBackoff)
			if retry := retryAfter(err); retry > 0 {
				delay = retry
			}
			a.logf("report failed: %v; retrying in %s", err, delay)
		}
		if !sleep(ctx, delay) {
			return
		}
	}
}

func (a *Agent) controlLoop(ctx context.Context) {
	failures := 0
	for {
		err := a.pollOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		var delay time.Duration
		if err == nil {
			failures = 0
			delay = a.control
		} else {
			failures++
			delay = backoff(a.control, failures, a.maxBackoff)
			if retry := retryAfter(err); retry > 0 {
				delay = retry
			}
			a.logf("control poll failed: %v; retrying in %s", err, delay)
		}
		if !sleep(ctx, delay) {
			return
		}
	}
}

func (a *Agent) reportOnce(ctx context.Context) error {
	now := a.now().UTC()
	stats, collectErr := a.collector.Collect()
	report := a.buildReport(now, stats, collectErr)
	if err := report.Validate(); err != nil {
		err = fmt.Errorf("report: validate: %w", err)
		a.outage.fail(now, err)
		return err
	}
	body, err := json.Marshal(report)
	if err != nil {
		err = fmt.Errorf("report: encode: %w", err)
		a.outage.fail(now, err)
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.reportURL, bytes.NewReader(body))
	if err != nil {
		err = fmt.Errorf("report: request: %w", err)
		a.outage.fail(now, err)
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.reportKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "diy-host/"+a.version)

	resp, err := a.client.Do(req)
	if err != nil {
		err = fmt.Errorf("report: %w", err)
		a.outage.fail(now, err)
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))

	if resp.StatusCode != http.StatusAccepted {
		err := &statusError{Op: "report", Code: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), a.now())}
		a.outage.fail(now, err)
		return err
	}
	a.outage.succeed()
	return nil
}

func (a *Agent) buildReport(now time.Time, stats Stats, collectErr error) info.DeviceInfo {
	health := "ok"
	metrics := make([]info.Metric, 0, 6)
	states := make([]info.State, 0, 6)

	if stats.CPUPercent != nil {
		metrics = append(metrics, info.Metric{
			Key: "cpu.percent", Label: "CPU", Unit: "percent", Value: *stats.CPUPercent,
		})
	}
	if stats.MemTotal > 0 {
		metrics = append(metrics,
			info.Metric{Key: "mem.used.bytes", Label: "Memory used", Unit: "bytes", Value: stats.MemUsed},
			info.Metric{Key: "mem.total.bytes", Label: "Memory total", Unit: "bytes", Value: stats.MemTotal},
		)
	}
	if stats.DiskTotal > 0 {
		metrics = append(metrics,
			info.Metric{Key: "disk.used.bytes", Label: "Disk used", Unit: "bytes", Value: stats.DiskUsed},
			info.Metric{Key: "disk.total.bytes", Label: "Disk total", Unit: "bytes", Value: stats.DiskTotal},
		)
	}
	if stats.TempCelsius != nil {
		metrics = append(metrics, info.Metric{
			Key: "temp.celsius", Label: "Temperature", Unit: "celsius", Value: *stats.TempCelsius,
		})
	}
	if stats.Load1 != nil {
		metrics = append(metrics,
			info.Metric{Key: "load.1", Label: "Load 1m", Unit: "count", Value: *stats.Load1},
			info.Metric{Key: "load.5", Label: "Load 5m", Unit: "count", Value: *stats.Load5},
			info.Metric{Key: "load.15", Label: "Load 15m", Unit: "count", Value: *stats.Load15},
		)
	}

	if stats.OS != "" {
		states = append(states, info.State{Key: "os.distribution", Label: "OS", Value: stats.OS, Severity: "ok"})
	}
	if stats.Kernel != "" {
		states = append(states, info.State{Key: "kernel", Label: "Kernel", Value: stats.Kernel, Severity: "ok"})
	}
	if stats.Arch != "" {
		states = append(states, info.State{Key: "arch", Label: "Architecture", Value: stats.Arch, Severity: "ok"})
	}
	states = append(states,
		info.State{Key: "agent.version", Label: "Agent version", Value: a.version, Severity: "ok"},
		info.State{Key: "hostname", Label: "Hostname", Value: a.hostname, Severity: "ok"},
	)
	if collectErr != nil {
		health = "error"
		states = append(states, info.State{
			Key: "collection", Label: "Collection", Value: collectErr.Error(), Severity: "error",
		})
	}

	return info.DeviceInfo{
		Schema:      info.SchemaV1,
		CollectedAt: now,
		Kind:        "diy-host",
		Instance: info.Instance{
			ID:            a.hostname,
			Name:          a.hostname,
			Model:         "Host agent",
			Version:       a.version,
			Address:       a.address,
			UptimeSeconds: stats.Uptime,
			Health:        health,
		},
		Metrics:      metrics,
		States:       states,
		Entities:     []info.Entity{},
		Capabilities: []string{"host.update", "host.deploy", "host.undeploy"},
		Outage:       a.outage.pending(now),
	}
}

func (a *Agent) pollOnce(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.commandsURL, nil)
	if err != nil {
		return fmt.Errorf("commands: request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+a.controlKey)
	req.Header.Set("User-Agent", "diy-host/"+a.version)

	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("commands: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNoContent:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil
	case http.StatusOK:
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return &statusError{Op: "commands", Code: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), a.now())}
	}

	var payload struct {
		Command command `json:"command"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&payload); err != nil {
		return fmt.Errorf("commands: decode: %w", err)
	}
	if payload.Command.ID == "" {
		return errors.New("commands: response has no command id")
	}

	if result, ok := a.done[payload.Command.ID]; ok {
		return a.postAndMaybeRestart(ctx, payload.Command.ID, result)
	}
	result := a.execute(ctx, payload.Command)
	a.remember(payload.Command.ID, result)
	return a.postAndMaybeRestart(ctx, payload.Command.ID, result)
}

func (a *Agent) postAndMaybeRestart(ctx context.Context, id string, result commandResult) error {
	if err := a.postResult(ctx, id, result); err != nil {
		return err
	}
	if a.updatedPath == "" {
		return nil
	}
	path := a.updatedPath
	a.updatedPath = ""
	a.logf("diy-host: update installed; exec %s", path)
	args := append([]string{path}, os.Args[1:]...)
	if err := syscall.Exec(path, args, os.Environ()); err != nil {
		return fmt.Errorf("exec updated binary: %w", err)
	}
	return nil
}

// execute handles only the fixed actions this agent implements.
func (a *Agent) execute(ctx context.Context, cmd command) commandResult {
	switch cmd.Action {
	case "host.update":
		return a.update()
	case "host.deploy":
		return a.deploy(ctx, cmd.Params)
	case "host.undeploy":
		return a.undeploy(ctx, cmd.Params)
	default:
		return commandResult{
			Status: "failed",
			Result: map[string]any{"action": cmd.Action},
			Error:  fmt.Sprintf("unsupported action %q", cmd.Action),
		}
	}
}

func (a *Agent) update() commandResult {
	arch := runtime.GOARCH
	if arch == "arm" {
		arch = "armv7"
	}
	asset := "diy-host-" + runtime.GOOS + "-" + arch
	base := a.endpoint + "/install/diy-host/" + asset
	body, err := a.download(base, 32<<20)
	if err != nil {
		return commandResult{Status: "failed", Error: "download binary: " + err.Error()}
	}
	sumBody, err := a.download(base+".sha256", 1<<20)
	if err != nil {
		return commandResult{Status: "failed", Error: "download checksum: " + err.Error()}
	}
	fields := strings.Fields(string(sumBody))
	if len(fields) == 0 {
		return commandResult{Status: "failed", Error: "checksum file is empty"}
	}
	got := sha256.Sum256(body)
	if !strings.EqualFold(fields[0], hex.EncodeToString(got[:])) {
		return commandResult{Status: "failed", Error: "checksum does not match"}
	}

	exe, err := os.Executable()
	if err != nil {
		return commandResult{Status: "failed", Error: "locate executable: " + err.Error()}
	}
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".diy-host-update-*")
	if err != nil {
		return commandResult{Status: "failed", Error: "create update file: " + err.Error()}
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return commandResult{Status: "failed", Error: "chmod update file: " + err.Error()}
	}
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return commandResult{Status: "failed", Error: "write update file: " + err.Error()}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return commandResult{Status: "failed", Error: "sync update file: " + err.Error()}
	}
	if err := tmp.Close(); err != nil {
		return commandResult{Status: "failed", Error: "close update file: " + err.Error()}
	}
	if err := os.Rename(name, exe); err != nil {
		return commandResult{Status: "failed", Error: "install update: " + err.Error()}
	}
	a.updatedPath = exe
	return commandResult{Status: "succeeded", Result: map[string]any{"updated": true, "asset": asset}}
}

// deploy installs one integration on this host. The installer is downloaded
// from the orchestrator, and the one-time enrollment token is passed in the
// environment rather than argv so it does not appear in process listings.
func (a *Agent) deploy(ctx context.Context, raw map[string]any) commandResult {
	projectID := paramText(raw, "project_id")
	projectName := paramText(raw, "project_name")
	kind := paramText(raw, "kind")
	token := paramText(raw, "token")
	console := paramText(raw, "console")
	instance := paramText(raw, "instance_name")
	parent := paramText(raw, "parent_iface")
	accel := paramText(raw, "accel")
	force := paramBool(raw, "force")

	if projectID == "" {
		return commandResult{Status: "failed", Error: "project_id is required"}
	}
	if token == "" {
		return commandResult{Status: "failed", Error: "enrollment token is required"}
	}
	if !deployKindSupported(kind) {
		return commandResult{Status: "failed", Error: fmt.Sprintf("unsupported integration %q", kind)}
	}
	if kind == "diy-port" && console == "" {
		return commandResult{Status: "failed", Error: "console is required"}
	}
	if instance == "" {
		instance = "main"
	}
	if accel == "" {
		accel = "auto"
	}
	if !force && a.deploymentExists(projectID) {
		return commandResult{
			Status: "succeeded",
			Result: map[string]any{
				"already":      true,
				"project_id":   projectID,
				"project_name": projectName,
				"kind":         kind,
				"instance":     instance,
			},
		}
	}

	installer := ""
	switch kind {
	case "diy-port":
		installer = "/install/diy-port.sh"
	case "diy-key":
		installer = "/install/diy-key.sh"
	case "diy-sdwan":
		installer = "/install/diy-sdwan.sh"
	default:
		return commandResult{Status: "failed", Error: fmt.Sprintf("no installer for integration %q", kind)}
	}
	body, err := a.download(a.endpoint+installer, 1<<20)
	if err != nil {
		return commandResult{Status: "failed", Error: "download installer: " + err.Error()}
	}
	dir, err := os.MkdirTemp("", "diy-host-deploy-*")
	if err != nil {
		return commandResult{Status: "failed", Error: "create installer directory: " + err.Error()}
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "install.sh")
	if err := os.WriteFile(script, body, 0o700); err != nil {
		return commandResult{Status: "failed", Error: "write installer: " + err.Error()}
	}

	args := []string{script, "--orchestrator", a.endpoint, "--name", instance}
	switch kind {
	case "diy-port":
		args = append(args, "--console", console, "--accel", accel)
	case "diy-key":
		if console != "" {
			args = append(args, "--console", console)
		}
	case "diy-sdwan":
		// The hub is named by the deployment; no per-site console is needed here.
	}
	if parent != "" && kind != "diy-sdwan" {
		args = append(args, "--parent-iface", parent)
	}
	run := exec.CommandContext(ctx, "/bin/sh", args...)
	run.Env = deployEnv(token)
	var output tailBuffer
	run.Stdout = &output
	run.Stderr = &output
	if err := run.Run(); err != nil {
		detail := strings.TrimSpace(output.String())
		if detail != "" {
			detail = ": " + tailText(detail, 500)
		}
		return commandResult{Status: "failed", Error: "installer failed" + detail}
	}

	unit := ""
	sourceDir := ""
	switch kind {
	case "diy-port":
		unit = "aiport-instance-" + instance + ".service"
		sourceDir = "/opt/diy-port"
	case "diy-key":
		unit = "diy-key-instance-" + instance + ".service"
		sourceDir = "/opt/diy-key"
	case "diy-sdwan":
		unit = "sdwand.service"
		sourceDir = "/opt/sdwan"
	}
	marker := deploymentMarker{
		ProjectID:   projectID,
		ProjectName: projectName,
		Kind:        kind,
		Instance:    instance,
		Unit:        unit,
		Dir:         sourceDir,
		DeployedAt:  a.now().UTC(),
	}
	if err := a.saveDeployment(marker); err != nil {
		return commandResult{Status: "failed", Error: "record deployment: " + err.Error()}
	}
	result := map[string]any{
		"deployed":     true,
		"project_id":   projectID,
		"project_name": projectName,
		"kind":         kind,
		"instance":     instance,
		"unit":         unit,
	}
	if kind == "diy-sdwan" {
		result["web_ui"] = "http://127.0.0.1:8080"
		result["web_user"] = "admin"
		result["password_file"] = "/etc/sdwand/web-password"
		result["hub_firewall"] = "off"
	}
	return commandResult{Status: "succeeded", Result: result}
}

func (a *Agent) undeploy(ctx context.Context, raw map[string]any) commandResult {
	projectID := paramText(raw, "project_id")
	if projectID == "" {
		return commandResult{Status: "failed", Error: "project_id is required"}
	}
	markerPath := a.deploymentPath(projectID)
	if markerPath == "" {
		return commandResult{Status: "failed", Error: "the host has no state directory"}
	}
	data, err := os.ReadFile(markerPath)
	if errors.Is(err, os.ErrNotExist) {
		return commandResult{Status: "failed", Error: "no deployment marker for this project"}
	}
	if err != nil {
		return commandResult{Status: "failed", Error: "read deployment marker: " + err.Error()}
	}
	var marker deploymentMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		return commandResult{Status: "failed", Error: "parse deployment marker: " + err.Error()}
	}
	switch marker.Kind {
	case "diy-port":
		return a.undeployPort(ctx, markerPath, projectID, marker)
	case "diy-key":
		return a.undeployKey(ctx, markerPath, projectID, marker)
	case "diy-sdwan":
		return a.undeploySDWAN(ctx, markerPath, projectID, marker)
	default:
		return commandResult{Status: "failed", Error: fmt.Sprintf("unsupported integration %q", marker.Kind)}
	}
}

func (a *Agent) undeployPort(ctx context.Context, markerPath, projectID string, marker deploymentMarker) commandResult {
	unit := marker.Unit
	if unit == "" && marker.Instance != "" {
		unit = "aiport-instance-" + marker.Instance + ".service"
	}
	if !unitNamePattern.MatchString(unit) {
		return commandResult{Status: "failed", Error: "deployment marker has an invalid unit name"}
	}
	instance := strings.TrimSuffix(strings.TrimPrefix(unit, "aiport-instance-"), ".service")
	if !instanceNamePattern.MatchString(instance) {
		return commandResult{Status: "failed", Error: "deployment marker has an invalid instance name"}
	}

	unitPath := filepath.Join(a.systemRoot, "etc/systemd/system", unit)
	dropinDir := unitPath + ".d"
	envPath := filepath.Join(a.systemRoot, "etc/diy-port", "orchestrator-"+instance+".env")
	if _, err := os.Stat(unitPath); err == nil {
		if err := a.runSystemctl(ctx, "disable", "--now", unit); err != nil {
			return commandResult{Status: "failed", Error: "stop unit: " + err.Error()}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return commandResult{Status: "failed", Error: "inspect unit: " + err.Error()}
	}
	for _, path := range []string{unitPath, envPath} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return commandResult{Status: "failed", Error: "remove " + path + ": " + err.Error()}
		}
	}
	if err := os.RemoveAll(dropinDir); err != nil {
		return commandResult{Status: "failed", Error: "remove unit drop-in: " + err.Error()}
	}
	if err := a.runSystemctl(ctx, "daemon-reload"); err != nil {
		return commandResult{Status: "failed", Error: "reload systemd: " + err.Error()}
	}
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return commandResult{Status: "failed", Error: "remove deployment marker: " + err.Error()}
	}
	return undeployResult(projectID, marker.Kind, instance, unit)
}

func (a *Agent) undeployKey(ctx context.Context, markerPath, projectID string, marker deploymentMarker) commandResult {
	instance := marker.Instance
	if !instanceNamePattern.MatchString(instance) {
		return commandResult{Status: "failed", Error: "deployment marker has an invalid instance name"}
	}
	dir := marker.Dir
	if dir == "" {
		dir = "/opt/diy-key"
	}
	unit := marker.Unit
	if unit == "" {
		unit = "diy-key-instance-" + instance + ".service"
	}
	python := filepath.Join(dir, "venv", "bin", "python")
	if _, err := os.Stat(python); err != nil {
		return commandResult{Status: "failed", Error: "diy-key venv is missing: " + err.Error()}
	}
	run := exec.CommandContext(ctx, python, "core/instance_manager.py", "destroy", instance)
	run.Dir = filepath.Join(dir, "diykey")
	var output tailBuffer
	run.Stdout = &output
	run.Stderr = &output
	if err := run.Run(); err != nil {
		detail := strings.TrimSpace(output.String())
		if detail != "" {
			detail = ": " + tailText(detail, 500)
		}
		return commandResult{Status: "failed", Error: "instance manager failed" + detail}
	}
	envPath := filepath.Join(dir, "diykey", "instances", instance, "diykey.env")
	if err := os.Remove(envPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return commandResult{Status: "failed", Error: "remove orchestrator env: " + err.Error()}
	}
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return commandResult{Status: "failed", Error: "remove deployment marker: " + err.Error()}
	}
	return undeployResult(projectID, marker.Kind, instance, unit)
}

func (a *Agent) undeploySDWAN(ctx context.Context, markerPath, projectID string, marker deploymentMarker) commandResult {
	unit := marker.Unit
	if unit == "" {
		unit = "sdwand.service"
	}
	if unit != "sdwand.service" {
		return commandResult{Status: "failed", Error: "deployment marker has an invalid unit name"}
	}
	unitPath := filepath.Join(a.systemRoot, "etc/systemd/system", unit)
	if _, err := os.Stat(unitPath); err == nil {
		if err := a.runSystemctl(ctx, "disable", "--now", unit); err != nil {
			return commandResult{Status: "failed", Error: "stop unit: " + err.Error()}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return commandResult{Status: "failed", Error: "inspect unit: " + err.Error()}
	}
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return commandResult{Status: "failed", Error: "remove unit: " + err.Error()}
	}
	envPath := filepath.Join(a.systemRoot, "etc/sdwand/env")
	if err := os.Remove(envPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return commandResult{Status: "failed", Error: "remove orchestrator env: " + err.Error()}
	}
	if err := a.runSystemctl(ctx, "daemon-reload"); err != nil {
		return commandResult{Status: "failed", Error: "reload systemd: " + err.Error()}
	}
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return commandResult{Status: "failed", Error: "remove deployment marker: " + err.Error()}
	}
	return undeployResult(projectID, marker.Kind, marker.Instance, unit)
}

func undeployResult(projectID, kind, instance, unit string) commandResult {
	return commandResult{
		Status: "succeeded",
		Result: map[string]any{
			"undeployed": true,
			"project_id": projectID,
			"kind":       kind,
			"instance":   instance,
			"unit":       unit,
		},
	}
}

func deployKindSupported(kind string) bool {
	for _, k := range control.HostDeployKinds {
		if k == kind {
			return true
		}
	}
	return false
}

func paramText(raw map[string]any, key string) string {
	if raw == nil {
		return ""
	}
	if v, ok := raw[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func paramBool(raw map[string]any, key string) bool {
	if raw == nil {
		return false
	}
	switch v := raw[key].(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "on", "yes":
			return true
		}
	}
	return false
}

func deployEnv(token string) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, item := range os.Environ() {
		if strings.HasPrefix(item, "DIY_ORCHESTRATOR_") {
			continue
		}
		env = append(env, item)
	}
	return append(env, "DIY_ORCHESTRATOR_TOKEN="+token)
}

type deploymentMarker struct {
	ProjectID   string    `json:"project_id"`
	ProjectName string    `json:"project_name"`
	Kind        string    `json:"kind"`
	Instance    string    `json:"instance"`
	Unit        string    `json:"unit,omitempty"`
	Dir         string    `json:"dir,omitempty"`
	DeployedAt  time.Time `json:"deployed_at"`
}

func (a *Agent) deploymentPath(projectID string) string {
	if a.stateDir == "" {
		return ""
	}
	return filepath.Join(a.stateDir, "deployments", projectID+".json")
}

func (a *Agent) deploymentExists(projectID string) bool {
	path := a.deploymentPath(projectID)
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func (a *Agent) saveDeployment(m deploymentMarker) error {
	path := a.deploymentPath(m.ProjectID)
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".deploy-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

type tailBuffer struct {
	buf bytes.Buffer
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	n, err := b.buf.Write(p)
	if b.buf.Len() > 8192 {
		data := b.buf.Bytes()
		keep := append([]byte(nil), data[len(data)-8192:]...)
		b.buf.Reset()
		b.buf.Write(keep)
	}
	return n, err
}

func (b *tailBuffer) String() string { return b.buf.String() }

func tailText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return "..." + s[len(s)-max:]
}

func (a *Agent) download(target string, limit int64) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "diy-host/"+a.version)
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func (a *Agent) postResult(ctx context.Context, id string, result commandResult) error {
	body, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("result: encode: %w", err)
	}
	target := a.commandsURL + "/" + url.PathEscape(id) + "/result"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("result: request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+a.controlKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "diy-host/"+a.version)

	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("result: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK {
		return &statusError{Op: "result", Code: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), a.now())}
	}
	return nil
}

func (a *Agent) remember(id string, result commandResult) {
	a.done[id] = result
	a.order = append(a.order, id)
	if len(a.order) > maxRememberedCommands {
		oldest := a.order[0]
		a.order = a.order[1:]
		delete(a.done, oldest)
	}
}

func (a *Agent) logf(format string, args ...any) {
	if a.logger != nil {
		a.logger.Printf(format, args...)
	}
}

type statusError struct {
	Op         string
	Code       int
	RetryAfter time.Duration
}

func (e *statusError) Error() string {
	return fmt.Sprintf("%s: HTTP %d", e.Op, e.Code)
}

func retryAfter(err error) time.Duration {
	var se *statusError
	if errors.As(err, &se) {
		return se.RetryAfter
	}
	return 0
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		if d := when.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

func backoff(base time.Duration, failures int, max time.Duration) time.Duration {
	if base <= 0 {
		base = time.Second
	}
	if max <= 0 {
		max = 5 * time.Minute
	}
	if failures < 1 {
		failures = 1
	}
	d := base
	for i := 1; i < failures; i++ {
		if d >= max/2 {
			return max
		}
		d *= 2
	}
	if d > max {
		return max
	}
	return d
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return false
		default:
			return true
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
