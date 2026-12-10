package plugin

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations"
)

// ErrNotRunning is returned when a request is made before Start or after a
// process exit.
var ErrNotRunning = errors.New("plugin is not running")

// Config identifies the executable and the capabilities the manifest promises.
type Config struct {
	Kind      string
	Command   string
	Args      []string
	Dir       string
	Providers []string
	// AllowExternal permits an absolute command outside Dir. Manifests leave
	// this false; tests and special launchers can opt in.
	AllowExternal bool
	// Env adds explicit entries to the sidecar environment. It is for tests
	// and special launchers; production integrations normally leave it empty.
	Env []string
}

// pluginEnvAllow lists the inherited variables a sidecar may see. Secrets and
// orchestrator configuration are deliberately absent; integrations receive
// project data through the protocol instead.
var pluginEnvAllow = map[string]bool{
	"PATH": true, "HOME": true, "TMPDIR": true, "TMP": true, "TEMP": true,
	"LANG": true, "LC_ALL": true, "LC_CTYPE": true, "TZ": true,
	"SSL_CERT_FILE": true, "SSL_CERT_DIR": true, "SYSTEMROOT": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
	"http_proxy": true, "https_proxy": true, "no_proxy": true,
}

func pluginEnv(cfg Config) []string {
	values := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok && pluginEnvAllow[key] {
			values[key] = value
		}
	}
	for _, entry := range cfg.Env {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			values[key] = value
		}
	}
	values["DIY_ORCH_INTEGRATION_KIND"] = cfg.Kind
	values["DIY_ORCH_PLUGIN_CONTRACT"] = Contract
	out := make([]string, 0, len(values))
	for key, value := range values {
		out = append(out, key+"="+value)
	}
	sort.Strings(out)
	return out
}

// Client owns one plugin process and multiplexes JSON-RPC calls over its
// stdin/stdout. One process runs per integration kind.
type Client struct {
	cfg     Config
	command string

	writeMu sync.Mutex
	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	pending map[int64]chan rpcResult
	nextID  int64
	done    chan struct{}
	running bool
}

type rpcResult struct {
	resp response
	err  error
}

// NewClient resolves the command and validates the provider list. It does not
// start the process.
func NewClient(cfg Config) (*Client, error) {
	if cfg.Kind == "" {
		return nil, errors.New("plugin: integration kind is required")
	}
	if cfg.Command == "" {
		return nil, fmt.Errorf("plugin %s: command is required", cfg.Kind)
	}
	seen := make(map[string]bool, len(cfg.Providers))
	for _, provider := range cfg.Providers {
		if !integrations.ValidCapability(provider) {
			return nil, fmt.Errorf("plugin %s: unknown provider %q", cfg.Kind, provider)
		}
		if seen[provider] {
			return nil, fmt.Errorf("plugin %s: provider %q is listed twice", cfg.Kind, provider)
		}
		seen[provider] = true
	}
	command := cfg.Command
	if filepath.IsAbs(command) && !cfg.AllowExternal {
		return nil, fmt.Errorf("plugin %s: absolute command %q is not allowed", cfg.Kind, cfg.Command)
	}
	if !filepath.IsAbs(command) {
		resolved := filepath.Join(cfg.Dir, command)
		rel, err := filepath.Rel(cfg.Dir, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("plugin %s: command %q escapes %s", cfg.Kind, cfg.Command, cfg.Dir)
		}
		command = resolved
	}
	return &Client{
		cfg:     cfg,
		command: command,
		pending: make(map[int64]chan rpcResult),
	}, nil
}

// Start launches the process and completes the describe handshake. A second
// Start on a running client is a no-op.
func (c *Client) Start() error {
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return nil
	}
	cmd := exec.Command(c.command, c.cfg.Args...)
	cmd.Dir = c.cfg.Dir
	cmd.Env = pluginEnv(c.cfg)
	setChildDeathSignal(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		c.mu.Unlock()
		return fmt.Errorf("plugin %s: stdin: %w", c.cfg.Kind, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		c.mu.Unlock()
		return fmt.Errorf("plugin %s: stdout: %w", c.cfg.Kind, err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		c.mu.Unlock()
		return fmt.Errorf("plugin %s: stderr: %w", c.cfg.Kind, err)
	}
	if err := cmd.Start(); err != nil {
		c.mu.Unlock()
		return fmt.Errorf("plugin %s: start %s: %w", c.cfg.Kind, c.command, err)
	}
	done := make(chan struct{})
	c.cmd = cmd
	c.stdin = stdin
	c.pending = make(map[int64]chan rpcResult)
	c.done = done
	c.running = true
	c.mu.Unlock()

	go c.readLoop(stdout)
	go c.logStderr(stderr)
	go c.waitLoop(cmd, done)

	var describe DescribeResult
	if err := c.Call(MethodDescribe, nil, &describe, 5*time.Second); err != nil {
		c.Stop()
		return fmt.Errorf("plugin %s: describe: %w", c.cfg.Kind, err)
	}
	if describe.Contract != Contract {
		c.Stop()
		return fmt.Errorf("plugin %s: contract %q, want %q", c.cfg.Kind, describe.Contract, Contract)
	}
	reported := make(map[string]bool, len(describe.Providers))
	for _, provider := range describe.Providers {
		reported[provider] = true
	}
	for _, want := range c.cfg.Providers {
		if !reported[want] {
			c.Stop()
			return fmt.Errorf("plugin %s: declared %q but does not provide it", c.cfg.Kind, want)
		}
	}
	c.logf("started with providers %s", strings.Join(c.cfg.Providers, ", "))
	return nil
}

// Stop closes stdin, then kills the process if it does not exit promptly.
func (c *Client) Stop() error {
	c.mu.Lock()
	if !c.running || c.cmd == nil {
		c.mu.Unlock()
		return nil
	}
	stdin := c.stdin
	done := c.done
	cmd := c.cmd
	c.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	select {
	case <-done:
		return nil
	case <-time.After(3 * time.Second):
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	select {
	case <-done:
		return nil
	case <-time.After(2 * time.Second):
	}
	c.mu.Lock()
	if c.cmd == cmd {
		c.running = false
		c.cmd = nil
		c.stdin = nil
		for id, ch := range c.pending {
			delete(c.pending, id)
			ch <- rpcResult{err: errors.New("process did not stop")}
		}
	}
	c.mu.Unlock()
	return errors.New("plugin process did not stop")
}

// Running reports whether the process is alive and past the handshake.
func (c *Client) Running() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running
}

// Call sends one request and waits for its response. Concurrent calls are
// allowed; writes are serialized.
func (c *Client) Call(method string, params any, result any, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	c.mu.Lock()
	if !c.running || c.stdin == nil {
		c.mu.Unlock()
		return ErrNotRunning
	}
	id := c.nextID
	c.nextID++
	ch := make(chan rpcResult, 1)
	c.pending[id] = ch
	stdin := c.stdin
	done := c.done
	c.mu.Unlock()

	var raw json.RawMessage
	var err error
	if params != nil {
		raw, err = json.Marshal(params)
		if err != nil {
			c.dropPending(id)
			return fmt.Errorf("plugin %s: encode %s params: %w", c.cfg.Kind, method, err)
		}
	}
	body, err := json.Marshal(request{ID: id, Method: method, Params: raw})
	if err != nil {
		c.dropPending(id)
		return fmt.Errorf("plugin %s: encode %s: %w", c.cfg.Kind, method, err)
	}
	body = append(body, '\n')
	writeDone := make(chan error, 1)
	go func() {
		c.writeMu.Lock()
		_, err := stdin.Write(body)
		c.writeMu.Unlock()
		writeDone <- err
	}()
	select {
	case err := <-writeDone:
		if err != nil {
			c.dropPending(id)
			return fmt.Errorf("plugin %s: write %s: %w", c.cfg.Kind, method, err)
		}
	case <-time.After(timeout):
		c.dropPending(id)
		go c.Stop()
		return fmt.Errorf("plugin %s: write %s timed out after %s", c.cfg.Kind, method, timeout)
	case <-done:
		c.dropPending(id)
		return fmt.Errorf("plugin %s: process exited during %s", c.cfg.Kind, method)
	}

	select {
	case r := <-ch:
		if r.err != nil {
			return fmt.Errorf("plugin %s: %s: %w", c.cfg.Kind, method, r.err)
		}
		if result == nil {
			return nil
		}
		if err := json.Unmarshal(r.resp.Result, result); err != nil {
			return fmt.Errorf("plugin %s: decode %s: %w", c.cfg.Kind, method, err)
		}
		return nil
	case <-time.After(timeout):
		c.dropPending(id)
		return fmt.Errorf("plugin %s: %s timed out after %s", c.cfg.Kind, method, timeout)
	case <-done:
		c.dropPending(id)
		return fmt.Errorf("plugin %s: process exited during %s", c.cfg.Kind, method)
	}
}

func (c *Client) dropPending(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Client) readLoop(stdout io.Reader) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 32<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var resp response
		if err := json.Unmarshal(line, &resp); err != nil {
			c.logf("discarding malformed response: %v", err)
			continue
		}
		c.deliver(resp)
	}
	if err := scanner.Err(); err != nil {
		c.logf("stdout: %v", err)
	}
	go c.Stop()
}

func (c *Client) deliver(resp response) {
	c.mu.Lock()
	ch := c.pending[resp.ID]
	delete(c.pending, resp.ID)
	c.mu.Unlock()
	if ch == nil {
		return
	}
	r := rpcResult{resp: resp}
	if resp.Error != nil {
		r.err = resp.Error
	}
	ch <- r
}

func (c *Client) logStderr(stderr io.Reader) {
	scanner := bufio.NewScanner(stderr)
	scanner.Buffer(make([]byte, 16<<10), 1<<20)
	for scanner.Scan() {
		c.logf("%s", scanner.Text())
	}
}

func (c *Client) waitLoop(cmd *exec.Cmd, done chan struct{}) {
	err := cmd.Wait()
	c.mu.Lock()
	if c.cmd != cmd {
		c.mu.Unlock()
		return
	}
	c.running = false
	c.cmd = nil
	c.stdin = nil
	for id, ch := range c.pending {
		delete(c.pending, id)
		ch <- rpcResult{err: fmt.Errorf("process exited: %v", err)}
	}
	close(done)
	c.done = nil
	c.mu.Unlock()
	if err != nil {
		c.logf("exited: %v", err)
	} else {
		c.logf("exited")
	}
}

func (c *Client) logf(format string, args ...any) {
	log.Printf("integration %s plugin: "+format, append([]any{c.cfg.Kind}, args...)...)
}
