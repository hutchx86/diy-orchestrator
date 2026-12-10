package enroll

import (
	"strings"
	"testing"
	"time"
)

func TestIssueAndRedeemOnce(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	m := New(time.Minute, func() time.Time { return now })

	token, err := m.Issue(Record{
		ProjectID: "9f2c1a44b7d8e310", ProjectName: "demo-port-2", Kind: "diy-port",
		ReportKey: "diyo_report", ControlKey: "diyo_control", ReportInterval: 30,
	})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if !strings.HasPrefix(token, Prefix) {
		t.Fatalf("token %q lacks prefix %q", token, Prefix)
	}

	rec, ok := m.Redeem(token)
	if !ok {
		t.Fatal("first redeem failed")
	}
	if rec.ProjectID != "9f2c1a44b7d8e310" || rec.ReportKey != "diyo_report" || rec.ControlKey != "diyo_control" {
		t.Fatalf("unexpected record: %+v", rec)
	}
	if _, ok := m.Redeem(token); ok {
		t.Fatal("token was reusable")
	}
}

func TestRedeemExpired(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	m := New(time.Minute, func() time.Time { return now })
	token, err := m.Issue(Record{ProjectID: "9f2c1a44b7d8e310"})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	now = now.Add(2 * time.Minute)
	if _, ok := m.Redeem(token); ok {
		t.Fatal("expired token was accepted")
	}
}

func TestRedeemUnknown(t *testing.T) {
	m := New(0, nil)
	if _, ok := m.Redeem(Prefix + "not-a-token"); ok {
		t.Fatal("unknown token was accepted")
	}
}

func TestPeekDoesNotConsume(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	m := New(time.Minute, func() time.Time { return now })
	token, err := m.Issue(Record{ProjectID: "p1", Kind: "diy-key"})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if rec, ok := m.Peek(token); !ok || rec.ProjectID != "p1" {
		t.Fatalf("peek = %+v %v", rec, ok)
	}
	if rec, ok := m.Redeem(token); !ok || rec.ProjectID != "p1" {
		t.Fatalf("redeem after peek = %+v %v", rec, ok)
	}
	if _, ok := m.Redeem(token); ok {
		t.Fatal("token was redeemed twice")
	}
}
