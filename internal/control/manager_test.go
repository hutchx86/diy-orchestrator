package control

import (
	"errors"
	"testing"
	"time"
)

func newTestManager() (*Manager, *time.Time) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	m := New(nil)
	m.now = func() time.Time { return now }
	return m, &now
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
