package control

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// testCatalog keeps the queue tests independent of the integration packages,
// which import this package and cannot be imported back here.
type testCatalog struct{}

func (testCatalog) Actions(kind string) []Action {
	return testActions[kind]
}

func (testCatalog) FindAction(kind, name string) (Action, bool) {
	for _, action := range testActions[kind] {
		if action.Name == name {
			return action, true
		}
	}
	return Action{}, false
}

var testActions = map[string][]Action{
	"diy-host": {
		{Name: "host.update", Interruptive: true},
		{
			Name: "host.deploy", Interruptive: true, LongRunning: true,
			Fields: []Field{
				{Name: "project_id", Type: "text", Required: true},
				{Name: "project_name", Type: "text", Required: true},
				{Name: "kind", Type: "select", Required: true, OptionsFrom: "integration"},
				{Name: "token", Type: "secret", Required: true},
				{Name: "instance_name", Type: "text"},
			},
		},
		{
			Name: "host.undeploy", Interruptive: true,
			Fields: []Field{{Name: "project_id", Type: "text", Required: true}},
		},
	},
	"diy-key": {
		{Name: "host.reboot", Interruptive: true},
		{
			Name:   "settings.set_interval",
			Fields: []Field{{Name: "seconds", Type: "number", Required: true}},
		},
	},
	"diy-sdwan": {
		{
			Name: "site.config", SecretResults: []string{"config"},
			Fields: []Field{{Name: "site_id", Type: "select", Required: true, OptionsFrom: "site"}},
		},
		{
			Name: "site.create", SecretResults: []string{"config"},
			Fields: []Field{
				{Name: "id", Type: "text", Required: true},
				{Name: "name", Type: "text", Required: true},
				{Name: "console_addr", Type: "text", Required: true},
				{Name: "api_key", Type: "secret", Required: true},
				{Name: "role", Type: "select", Required: true, Options: []string{"spoke", "hub"}},
				{Name: "lan_subnets", Type: "list"},
			},
		},
	},
}

func newTestManager() (*Manager, *time.Time) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	m := New(nil)
	m.now = func() time.Time { return now }
	m.SetCatalog(testCatalog{})
	return m, &now
}

func TestSecretResultRevealedOnce(t *testing.T) {
	m, _ := newTestManager()
	cmd, err := m.Submit("p", "diy-sdwan", "site.config", map[string]any{"site_id": "site-a"}, false, "admin")
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	next, ok := m.Next("p")
	if !ok || next.ID != cmd.ID {
		t.Fatal("command was not delivered")
	}
	if _, err := m.Result("p", cmd.ID, "succeeded",
		map[string]any{"site_id": "site-a", "config": "PRIVATE KEY"}, ""); err != nil {
		t.Fatalf("Result: %v", err)
	}

	listed := m.List("p", 1)[0]
	if !listed.HasSecretResult || listed.ResultRevealed {
		t.Fatalf("listed = %+v", listed)
	}
	if listed.Result["config"] != "[redacted]" {
		t.Fatalf("secret in history = %#v", listed.Result)
	}
	if listed.Result["site_id"] != "site-a" {
		t.Fatalf("non-secret field lost: %#v", listed.Result)
	}

	revealed, err := m.RevealResult("p", cmd.ID)
	if err != nil {
		t.Fatalf("RevealResult: %v", err)
	}
	if revealed["config"] != "PRIVATE KEY" {
		t.Fatalf("revealed = %#v", revealed)
	}
	if _, err := m.RevealResult("p", cmd.ID); !errors.Is(err, ErrAlreadyRevealed) {
		t.Fatalf("second reveal = %v, want ErrAlreadyRevealed", err)
	}
	after := m.List("p", 1)[0]
	if !after.ResultRevealed || after.Result["config"] != "[redacted]" {
		t.Fatalf("after reveal = %+v", after)
	}
}

func TestHostDeployGetsLongLease(t *testing.T) {
	m, now := newTestManager()
	cmd, err := m.Submit("host", "diy-host", "host.deploy", map[string]any{
		"project_id": "p", "project_name": "key-1", "kind": "diy-key",
		"token": "diyoe_test", "instance_name": "main",
	}, true, "admin")
	if err != nil {
		t.Fatal(err)
	}
	next, ok := m.Next("host")
	if !ok || next.ID != cmd.ID || next.LeaseUntil == nil {
		t.Fatalf("next = %+v ok=%v", next, ok)
	}
	if got := next.LeaseUntil.Sub(*now); got != longLease {
		t.Fatalf("lease = %s, want %s", got, longLease)
	}
}

func TestSubmitInternalAcceptsServerDescriptor(t *testing.T) {
	m, _ := newTestManager()
	params := map[string]any{
		"project_id": "p", "project_name": "port-1", "kind": "diy-port",
		"token": "diyoe_test", "instance_name": "main",
		"install": map[string]any{"console": "required"},
	}
	cmd, err := m.Submit("host", "diy-host", "host.deploy", params, true, "admin")
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("Submit with a server descriptor = %v, want unknown field", err)
	}
	cmd, err = m.SubmitInternal("host", "diy-host", "host.deploy", params, true, "server")
	if err != nil {
		t.Fatalf("SubmitInternal: %v", err)
	}
	next, ok := m.Next("host")
	if !ok || next.ID != cmd.ID {
		t.Fatalf("next = %+v ok=%v", next, ok)
	}
	if _, ok := next.Params["install"].(map[string]any); !ok {
		t.Fatalf("install descriptor missing from %+v", next.Params)
	}
}

func TestSubmitNextResult(t *testing.T) {
	m, _ := newTestManager()
	cmd, err := m.Submit("9f2c1a44b7d8e310", "diy-key", "host.reboot", nil, true, "admin")
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if cmd.Status != StatusPending {
		t.Fatalf("status = %s", cmd.Status)
	}

	next, ok := m.Next("9f2c1a44b7d8e310")
	if !ok {
		t.Fatal("Next returned no command")
	}
	if next.ID != cmd.ID || next.Status != StatusDelivered {
		t.Fatalf("next = %+v", next)
	}
	if _, ok := m.Next("9f2c1a44b7d8e310"); ok {
		t.Fatal("second Next returned a command while one is in flight")
	}

	res, err := m.Result("9f2c1a44b7d8e310", next.ID, "succeeded", map[string]any{"rebooted": true}, "")
	if err != nil {
		t.Fatalf("Result: %v", err)
	}
	if res.Status != StatusSucceeded {
		t.Fatalf("status = %s", res.Status)
	}
	// Idempotent repeat.
	if _, err := m.Result("9f2c1a44b7d8e310", next.ID, "succeeded", nil, ""); err != nil {
		t.Fatalf("repeat Result: %v", err)
	}
}

func TestConfirmationRequired(t *testing.T) {
	m, _ := newTestManager()
	if _, err := m.Submit("9f2c1a44b7d8e310", "diy-key", "host.reboot", nil, false, "admin"); !errors.Is(err, ErrConfirmation) {
		t.Fatalf("err = %v, want ErrConfirmation", err)
	}
	if _, err := m.Submit("9f2c1a44b7d8e310", "diy-key", "nope", nil, true, "admin"); !errors.Is(err, ErrInvalidAction) {
		t.Fatalf("err = %v, want ErrInvalidAction", err)
	}
}

func TestLeaseRetryThenExpire(t *testing.T) {
	m, now := newTestManager()
	m.lease = time.Second
	m.maxAttempts = 2

	if _, err := m.Submit("9f2c1a44b7d8e310", "diy-key", "host.reboot", nil, true, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Next("9f2c1a44b7d8e310"); !ok {
		t.Fatal("first delivery failed")
	}

	*now = now.Add(2 * time.Second)
	next, ok := m.Next("9f2c1a44b7d8e310")
	if !ok {
		t.Fatal("retry delivery failed")
	}
	if next.Attempts != 2 {
		t.Fatalf("attempts = %d", next.Attempts)
	}

	*now = now.Add(2 * time.Second)
	if _, ok := m.Next("9f2c1a44b7d8e310"); ok {
		t.Fatal("expired command was delivered again")
	}
	if got := m.List("9f2c1a44b7d8e310", 10); len(got) != 1 || got[0].Status != StatusExpired {
		t.Fatalf("list = %+v", got)
	}
}

func TestQueueFull(t *testing.T) {
	m, _ := newTestManager()
	m.maxPerProject = 1
	if _, err := m.Submit("9f2c1a44b7d8e310", "diy-key", "host.reboot", nil, true, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Submit("9f2c1a44b7d8e310", "diy-key", "host.reboot", nil, true, "admin"); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("err = %v, want ErrQueueFull", err)
	}
}

func TestCancel(t *testing.T) {
	m, _ := newTestManager()
	cmd, _ := m.Submit("9f2c1a44b7d8e310", "diy-key", "host.reboot", nil, true, "admin")
	got, err := m.Cancel("9f2c1a44b7d8e310", cmd.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusCancelled {
		t.Fatalf("status = %s", got.Status)
	}
	if _, ok := m.Next("9f2c1a44b7d8e310"); ok {
		t.Fatal("cancelled command was delivered")
	}
}

func TestInFlightCannotCancel(t *testing.T) {
	m, _ := newTestManager()
	m.Submit("9f2c1a44b7d8e310", "diy-key", "host.reboot", nil, true, "admin")
	next, _ := m.Next("9f2c1a44b7d8e310")
	if _, err := m.Cancel("9f2c1a44b7d8e310", next.ID); !errors.Is(err, ErrInFlight) {
		t.Fatalf("err = %v, want ErrInFlight", err)
	}
}

func TestSecretRedaction(t *testing.T) {
	m, _ := newTestManager()
	params := map[string]any{
		"id": "x", "name": "X", "console_addr": "192.0.2.1", "api_key": "super-secret",
		"role": "spoke", "lan_subnets": "192.0.2.0/24",
	}
	cmd, err := m.Submit("9f2c1a44b7d8e310", "diy-sdwan", "site.create", params, false, "admin")
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if cmd.Params["api_key"] != "[redacted]" {
		t.Fatalf("submit params = %#v", cmd.Params)
	}
	next, _ := m.Next("9f2c1a44b7d8e310")
	if next.Params["api_key"] != "super-secret" {
		t.Fatalf("agent params = %#v", next.Params)
	}
	list := m.List("9f2c1a44b7d8e310", 10)
	if list[0].Params["api_key"] != "[redacted]" {
		t.Fatalf("list params = %#v", list[0].Params)
	}
}

func TestFinishedCommandsDropSecretsAndAreCapped(t *testing.T) {
	m := New(nil)
	m.SetCatalog(testCatalog{})
	cmd, err := m.Submit("host", "diy-host", "host.deploy", map[string]any{
		"project_id": "p1", "project_name": "one", "kind": "diy-port", "token": "diyoe_secret",
	}, true, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := m.Next("host"); !ok || got.Params["token"] != "diyoe_secret" {
		t.Fatalf("agent did not receive the token: %+v", got.Params)
	}
	if _, err := m.Result("host", cmd.ID, "succeeded", nil, ""); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	stored := m.commands[cmd.ID].Params["token"]
	m.mu.Unlock()
	if stored != "[redacted]" {
		t.Fatalf("finished command still holds the token: %v", stored)
	}

	for i := 0; i < maxFinishedPerProject+10; i++ {
		c, err := m.Submit("busy", "diy-host", "host.update", nil, true, "admin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Cancel("busy", c.ID); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := m.Submit("busy", "diy-host", "host.update", nil, true, "admin")
	if err != nil {
		t.Fatal(err)
	}
	m.Sweep()
	if n := len(m.List("busy", 0)); n != maxFinishedPerProject+1 {
		t.Fatalf("history length = %d, want %d", n, maxFinishedPerProject+1)
	}
	if _, ok := m.Get("busy", pending.ID); !ok {
		t.Fatal("pruning dropped a pending command")
	}
}

func TestWaitWakesOnSubmit(t *testing.T) {
	m, _ := newTestManager()
	woken := make(chan bool, 1)
	go func() {
		_, ok := m.WaitNext(context.Background(), "p", time.Second)
		woken <- ok
	}()
	time.Sleep(10 * time.Millisecond)
	if _, err := m.Submit("p", "diy-key", "host.reboot", nil, true, "test"); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	select {
	case ok := <-woken:
		if !ok {
			t.Fatal("Wait returned false after a submit")
		}
	case <-time.After(time.Second):
		t.Fatal("Wait did not wake on submit")
	}
}

func TestWaitTimesOut(t *testing.T) {
	m, _ := newTestManager()
	start := time.Now()
	if _, ok := m.WaitNext(context.Background(), "p", 20*time.Millisecond); ok {
		t.Fatal("WaitNext returned a command without a submit")
	}
	if elapsed := time.Since(start); elapsed < 15*time.Millisecond {
		t.Fatalf("Wait returned after %s, want about 20ms", elapsed)
	}
}

func TestRedactSettingsSecrets(t *testing.T) {
	value := map[string]any{
		"modules": []any{map[string]any{
			"settings": []any{
				map[string]any{"key": "PUBLIC", "kind": "text", "value": "visible"},
				map[string]any{"key": "SECRET", "kind": "secret", "value": "hide-me"},
				map[string]any{"key": "FLAG_SECRET", "secret": true, "value": "hide-too"},
			},
		}},
	}
	redactSettingsSecrets(value)
	raw, _ := json.Marshal(value)
	text := string(raw)
	if strings.Contains(text, "hide-me") || strings.Contains(text, "hide-too") {
		t.Fatalf("secret settings survived redaction: %s", text)
	}
	if !strings.Contains(text, "visible") {
		t.Fatalf("non-secret setting was redacted: %s", text)
	}
}
