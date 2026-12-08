package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/info"
)

var testPepper = bytes.Repeat([]byte{5}, 32)

func openTest(t *testing.T, ttl time.Duration) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir, testPepper, Options{KeyTTL: ttl, KeyRenewWindow: ttl / 3})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s, dir
}

func doc(kind string) info.DeviceInfo {
	return info.DeviceInfo{
		Schema: info.SchemaV1,
		Kind:   kind,
		Instance: info.Instance{
			ID:     "dev-1",
			Name:   "dev-1",
			Health: "ok",
		},
		Metrics: []info.Metric{
			{Key: "cpu.percent", Label: "CPU", Unit: "percent", Value: 12.0},
		},
	}
}

func TestCreateAuthenticateReportReload(t *testing.T) {
	s, dir := openTest(t, time.Hour)
	project, token, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if len(project.Keys) != 1 || project.Keys[0].ID == "" {
		t.Fatalf("keys = %+v", project.Keys)
	}

	now := time.Now()
	view, key, err := s.Authenticate(token, now, apikey.ScopeReport)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if view.ID != project.ID || key.ID != project.Keys[0].ID {
		t.Fatal("authenticated the wrong project or key")
	}
	if err := s.RecordReport(view.ID, key.ID, doc("diy-key"), now); err != nil {
		t.Fatalf("RecordReport: %v", err)
	}

	snapshot := s.Snapshot()
	if len(snapshot) != 1 || snapshot[0].Report == nil {
		t.Fatal("report was not stored")
	}
	if snapshot[0].LastReportAt == nil {
		t.Fatal("LastReportAt was not set")
	}

	raw, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(token)) {
		t.Fatal("plaintext API key was persisted")
	}
	info, err := os.Stat(filepath.Join(dir, "projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("projects.json mode = %o, want 600", info.Mode().Perm())
	}
	audit, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(audit, []byte("report_accepted")) {
		t.Fatal("high-volume report event should not be audited")
	}
	if bytes.Contains(audit, []byte(token)) {
		t.Fatal("audit log contains the plaintext key")
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, testPepper, Options{KeyTTL: time.Hour, KeyRenewWindow: time.Hour / 3})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	if got := reopened.Snapshot(); len(got) != 1 || got[0].Report == nil {
		t.Fatal("report did not survive reopen")
	}
}

func TestRevoke(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	project, token, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeKey(project.ID, project.Keys[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(token, time.Now(), apikey.ScopeReport); err == nil {
		t.Fatal("revoked key still authenticated")
	}
	if err := s.RevokeKey(project.ID, project.Keys[0].ID); err != nil {
		t.Fatalf("second revoke should be idempotent: %v", err)
	}
}

func TestRecordReportUsesCollectedTimeAndOutage(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	project, _, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	received := time.Now().UTC()
	collected := received.Add(-2 * time.Hour)
	report := doc("diy-key")
	report.CollectedAt = collected
	report.Outage = &info.Outage{
		Start: collected, End: received, Failures: 4, LastError: "connection refused",
	}
	if err := s.RecordReport(project.ID, project.Keys[0].ID, report, received); err != nil {
		t.Fatal(err)
	}
	view, _ := s.Get(project.ID)
	if len(view.HistoryTimes) != 1 || !view.HistoryTimes[0].Equal(collected) {
		t.Fatalf("history times = %v, want %v", view.HistoryTimes, collected)
	}
	if view.LastOutage == nil || view.LastOutage.Failures != 4 {
		t.Fatalf("last outage = %+v", view.LastOutage)
	}
	if view.LastReportAt == nil || !view.LastReportAt.Equal(received) {
		t.Fatalf("last report = %v, want receive time %v", view.LastReportAt, received)
	}
}

func TestDeleteKeyRequiresRevoked(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	project, token, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	keyID := project.Keys[0].ID
	if err := s.DeleteKey(project.ID, keyID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("deleting an active key = %v, want ErrInvalid", err)
	}
	if _, _, err := s.Authenticate(token, time.Now(), apikey.ScopeReport); err != nil {
		t.Fatalf("active key stopped working: %v", err)
	}
	if err := s.RevokeKey(project.ID, keyID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteKey(project.ID, keyID); err != nil {
		t.Fatalf("DeleteKey: %v", err)
	}
	got, ok := s.Get(project.ID)
	if !ok || len(got.Keys) != 0 {
		t.Fatalf("keys after delete = %+v", got.Keys)
	}
	if err := s.DeleteKey(project.ID, keyID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestAuditRotatesAtSizeLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	a, err := openAudit(path, 180)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		a.Log("test_event", map[string]any{"n": i})
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{path, path + ".1"} {
		info, err := os.Stat(want)
		if err != nil {
			t.Fatalf("%s: %v", want, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %o", want, info.Mode().Perm())
		}
	}
}

func TestHostInstallPersistsWithoutSecrets(t *testing.T) {
	s, dir := openTest(t, time.Hour)
	host, _, err := s.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	dep, _, err := s.CreateProject("port-1", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetHost(dep.ID, host.ID); err != nil {
		t.Fatal(err)
	}
	install := &HostInstall{
		Kind: "diy-port", Console: "192.0.2.1", Instance: "main",
		Parent: "eth0", Accel: "auto", QueuedAt: time.Now().UTC(),
	}
	if err := s.SetHostInstall(dep.ID, install); err != nil {
		t.Fatal(err)
	}
	got, ok := s.Get(dep.ID)
	if !ok || got.HostInstall == nil || got.HostInstall.Instance != "main" {
		t.Fatalf("host install = %+v", got.HostInstall)
	}
	s.Close()

	s, err = Open(dir, testPepper, Options{KeyTTL: time.Hour, KeyRenewWindow: time.Hour / 3})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, ok = s.Get(dep.ID)
	if !ok || got.HostInstall == nil || got.HostInstall.Console != "192.0.2.1" {
		t.Fatalf("reloaded host install = %+v", got.HostInstall)
	}
}

func TestRenameProject(t *testing.T) {
	s, dir := openTest(t, time.Hour)
	host, _, err := s.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := s.CreateProject("port-1", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RenameProject(host.ID, "rack-1"); err != nil {
		t.Fatalf("RenameProject: %v", err)
	}
	got, ok := s.Get(host.ID)
	if !ok || got.Name != "rack-1" {
		t.Fatalf("renamed host = %+v", got)
	}
	if err := s.RenameProject(other.ID, "RACK-1"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate rename = %v, want ErrInvalid", err)
	}
	if err := s.RenameProject("missing", "rack-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing rename = %v, want ErrNotFound", err)
	}
	s.Close()

	s, err = Open(dir, testPepper, Options{KeyTTL: time.Hour, KeyRenewWindow: time.Hour / 3})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, ok = s.Get(host.ID)
	if !ok || got.Name != "rack-1" {
		t.Fatalf("reloaded host = %+v", got)
	}
}

func TestDeleteProject(t *testing.T) {
	s, dir := openTest(t, time.Hour)
	project, token, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	view, key, err := s.Authenticate(token, now, apikey.ScopeReport)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordReport(view.ID, key.ID, doc("diy-key"), now); err != nil {
		t.Fatal(err)
	}
	reportPath := filepath.Join(dir, "reports", project.ID+".json")
	if _, err := os.Stat(reportPath); err != nil {
		t.Fatalf("report file missing before delete: %v", err)
	}

	if err := s.DeleteProject(project.ID); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if _, ok := s.Get(project.ID); ok {
		t.Fatal("deleted project is still present")
	}
	if _, _, err := s.Authenticate(token, time.Now(), apikey.ScopeReport); err == nil {
		t.Fatal("deleted key still authenticated")
	}
	if _, err := os.Stat(reportPath); !os.IsNotExist(err) {
		t.Fatalf("report file still present: %v", err)
	}
	if history, _, err := s.queryHistory(project.ID, 10); err != nil || len(history) != 0 {
		t.Fatalf("samples after delete = %v, %v", history, err)
	}
	if err := s.DeleteProject(project.ID); err != ErrNotFound {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}

	reopened, err := Open(dir, testPepper, Options{KeyTTL: time.Hour, KeyRenewWindow: time.Hour / 3})
	if err != nil {
		t.Fatalf("Open after delete: %v", err)
	}
	if len(reopened.Snapshot()) != 0 {
		t.Fatal("deleted project survived a reload")
	}
	if _, _, err := reopened.Authenticate(token, time.Now(), apikey.ScopeReport); err == nil {
		t.Fatal("deleted key authenticated after reload")
	}
}

func TestHistoryPersistsAcrossReopen(t *testing.T) {
	s, dir := openTest(t, time.Hour)
	project, _, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := 0; i < 3; i++ {
		at := now.Add(time.Duration(i) * 30 * time.Second)
		d := doc("diy-key")
		d.Metrics = append(d.Metrics, info.Metric{
			Key: "mem.used_bytes", Label: "Memory used", Unit: "bytes", Value: 1e9,
		})
		if err := s.RecordReport(project.ID, project.Keys[0].ID, d, at); err != nil {
			t.Fatalf("RecordReport %d: %v", i, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dir, testPepper, Options{KeyTTL: time.Hour, KeyRenewWindow: time.Hour / 3})
	if err != nil {
		t.Fatalf("Open after restart: %v", err)
	}
	defer reopened.Close()
	view, ok := reopened.Get(project.ID)
	if !ok {
		t.Fatal("project missing after restart")
	}
	if len(view.History) != 3 {
		t.Fatalf("history = %d samples, want 3", len(view.History))
	}
	if _, ok := view.History[2]["cpu.percent"]; !ok {
		t.Fatal("restored sample is missing cpu.percent")
	}
	if _, ok := view.History[2]["mem.used_bytes"]; !ok {
		t.Fatal("restored sample is missing mem.used_bytes")
	}
}

func TestMigrateLegacyProjectIDs(t *testing.T) {
	s, dir := openTest(t, time.Hour)
	project, token, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordReport(project.ID, project.Keys[0].ID, doc("diy-key"), time.Now()); err != nil {
		t.Fatal(err)
	}
	legacyID := legacyIDPrefix + project.ID
	if _, err := s.db.Exec(`UPDATE samples SET project_id = ? WHERE project_id = ?`, legacyID, project.ID); err != nil {
		t.Fatalf("move samples to legacy id: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	projectsPath := filepath.Join(dir, "projects.json")
	raw, err := os.ReadFile(projectsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc persisted
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc.Projects[0].ID = legacyID
	for i := range doc.Projects[0].Keys {
		doc.Projects[0].Keys[i].ProjectID = legacyID
	}
	raw, err = json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectsPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	legacyReport := filepath.Join(dir, "reports", legacyID+".json")
	if err := os.Rename(filepath.Join(dir, "reports", project.ID+".json"), legacyReport); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir, testPepper, Options{KeyTTL: time.Hour, KeyRenewWindow: time.Hour / 3})
	if err != nil {
		t.Fatalf("Open after migration: %v", err)
	}
	defer reopened.Close()

	if _, ok := reopened.Get(legacyID); ok {
		t.Fatal("legacy project id still present")
	}
	view, ok := reopened.Get(project.ID)
	if !ok {
		t.Fatal("migrated project missing")
	}
	if got := reopened.projects[project.ID].Keys[0].ProjectID; got != project.ID {
		t.Fatalf("key project id = %q, want %q", got, project.ID)
	}
	if _, _, err := reopened.Authenticate(token, time.Now(), apikey.ScopeReport); err != nil {
		t.Fatalf("key no longer authenticates after migration: %v", err)
	}
	if len(view.History) != 1 {
		t.Fatalf("history = %d samples, want the sample moved with the id", len(view.History))
	}
	if _, err := os.Stat(legacyReport); !os.IsNotExist(err) {
		t.Fatalf("legacy report file still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "reports", project.ID+".json")); err != nil {
		t.Fatalf("migrated report file missing: %v", err)
	}
}

func TestSampleRetention(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, testPepper, Options{
		KeyTTL: time.Hour, KeyRenewWindow: time.Hour / 3, SampleRetention: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	project, _, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := s.RecordReport(project.ID, project.Keys[0].ID, doc("diy-key"), now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordReport(project.ID, project.Keys[0].ID, doc("diy-key"), now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir, testPepper, Options{
		KeyTTL: time.Hour, KeyRenewWindow: time.Hour / 3, SampleRetention: time.Hour,
	})
	if err != nil {
		t.Fatalf("Open after restart: %v", err)
	}
	defer reopened.Close()
	view, _ := reopened.Get(project.ID)
	if len(view.History) != 1 {
		t.Fatalf("history = %d samples, want the old one pruned", len(view.History))
	}
}

func TestProtectSettings(t *testing.T) {
	s, dir := openTest(t, time.Hour)
	project, _, err := s.CreateProject("key-1", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Protect(project.ID); err != nil || ok {
		t.Fatalf("Protect before set = %v, %v", ok, err)
	}
	if err := s.SetProtect(project.ID, ProtectSettings{APIKey: "test-key", Insecure: true}); err != nil {
		t.Fatalf("SetProtect: %v", err)
	}
	path := filepath.Join(dir, "protect", project.ID+".json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat protect file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("protect file mode = %o, want 600", info.Mode().Perm())
	}
	got, ok, err := s.Protect(project.ID)
	if err != nil || !ok || got.APIKey != "test-key" || !got.Insecure {
		t.Fatalf("Protect after set = %+v, %v, %v", got, ok, err)
	}
	if err := s.ClearProtect(project.ID); err != nil {
		t.Fatalf("ClearProtect: %v", err)
	}
	if _, ok, err := s.Protect(project.ID); err != nil || ok {
		t.Fatalf("Protect after clear = %v, %v", ok, err)
	}
	if err := s.SetProtect(project.ID, ProtectSettings{APIKey: "test-key"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProject(project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("protect file survived project delete: %v", err)
	}
}

func TestRotate(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	project, oldToken, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	oldID := project.Keys[0].ID
	view, newToken, err := s.RotateKey(project.ID, oldID, 0)
	if err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	if newToken == oldToken || len(view.Keys) != 2 {
		t.Fatal("rotation did not add a new key")
	}
	if _, _, err := s.Authenticate(oldToken, time.Now(), apikey.ScopeReport); err == nil {
		t.Fatal("old key still authenticated after rotation")
	}
	if _, _, err := s.Authenticate(newToken, time.Now(), apikey.ScopeReport); err != nil {
		t.Fatalf("new key failed: %v", err)
	}
}

func TestExpiry(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	_, token, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(token, time.Now().Add(2*time.Hour), apikey.ScopeReport); err == nil {
		t.Fatal("expired key still authenticated")
	}
}

func TestKindMismatch(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	project, _, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	keyID := project.Keys[0].ID
	err = s.RecordReport(project.ID, keyID, doc("diy-port"), time.Now())
	if err != ErrKindMismatch {
		t.Fatalf("RecordReport = %v, want ErrKindMismatch", err)
	}
}

func TestDuplicateName(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	if _, _, err := s.CreateProject("key-1", "diy-key", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateProject("KEY-1", "diy-key", 0); err == nil {
		t.Fatal("duplicate name was accepted")
	}
}

func TestTooManyKeys(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	project, _, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < defaultMaxKeys-1; i++ {
		if _, _, err := s.AddKey(project.ID, "extra", []string{apikey.ScopeReport}, 0); err != nil {
			t.Fatalf("AddKey %d: %v", i, err)
		}
	}
	if _, _, err := s.AddKey(project.ID, "extra", []string{apikey.ScopeReport}, 0); err != ErrTooManyKeys {
		t.Fatalf("AddKey over limit = %v, want ErrTooManyKeys", err)
	}
}

func TestInvalidName(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	if _, _, err := s.CreateProject("   ", "diy-key", 0); err == nil {
		t.Fatal("blank name was accepted")
	}
	if _, _, err := s.CreateProject(strings.Repeat("a", 65), "diy-key", 0); err == nil {
		t.Fatal("overlong name was accepted")
	}
}

func TestMaybeRenewExpiry(t *testing.T) {
	s, dir := openTest(t, 90*24*time.Hour)
	project, token, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := s.Authenticate(token, time.Now(), apikey.ScopeReport)
	if err != nil {
		t.Fatal(err)
	}
	created := key.CreatedAt

	notDue := created.Add(10 * 24 * time.Hour)
	if expiry, renewed := s.MaybeRenewExpiry(project.ID, key.ID, notDue); renewed || !expiry.Equal(*key.ExpiresAt) {
		t.Fatalf("early renewal: renewed=%v expiry=%v", renewed, expiry)
	}

	due := created.Add(70 * 24 * time.Hour)
	expiry, renewed := s.MaybeRenewExpiry(project.ID, key.ID, due)
	if !renewed {
		t.Fatal("key did not renew inside the window")
	}
	want := due.Add(90 * 24 * time.Hour)
	if !expiry.Equal(want) {
		t.Fatalf("expiry = %v, want %v", expiry, want)
	}
	if _, _, err := s.Authenticate(token, due.Add(24*time.Hour), apikey.ScopeReport); err != nil {
		t.Fatalf("renewed key failed: %v", err)
	}
	audit, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "key_renewed") {
		t.Fatal("audit log has no key_renewed event")
	}
}

func TestScopeSeparation(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	project, reportToken, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, _, err := s.Authenticate(reportToken, now, apikey.ScopeControl); err == nil {
		t.Fatal("report key authenticated with the control scope")
	}
	_, controlToken, err := s.AddKey(project.ID, "control", []string{apikey.ScopeControl}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(controlToken, now, apikey.ScopeControl); err != nil {
		t.Fatalf("control key failed: %v", err)
	}
	if _, _, err := s.Authenticate(controlToken, now, apikey.ScopeReport); err == nil {
		t.Fatal("control key authenticated with the report scope")
	}
}

func TestRecordReportBackfillsBufferedSamples(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	project, _, err := s.CreateProject("key-1", "diy-key", 0)
	if err != nil {
		t.Fatal(err)
	}
	received := time.Now().UTC()
	report := doc("diy-key")
	report.CollectedAt = received
	report.Samples = []info.Sample{
		{
			CollectedAt: received.Add(-3 * time.Minute),
			Metrics:     map[string]float64{"cpu.percent": 10},
		},
		{
			CollectedAt: received.Add(-2 * time.Minute),
			Metrics:     map[string]float64{"cpu.percent": 20},
		},
	}
	if err := s.RecordReport(project.ID, project.Keys[0].ID, report, received); err != nil {
		t.Fatal(err)
	}
	view, _ := s.Get(project.ID)
	if len(view.HistoryTimes) != 3 {
		t.Fatalf("history = %d samples, want 3", len(view.HistoryTimes))
	}
	wantTimes := []time.Time{received.Add(-3 * time.Minute), received.Add(-2 * time.Minute), received}
	wantValues := []float64{10, 20, 12}
	for i := range wantTimes {
		if !view.HistoryTimes[i].Equal(wantTimes[i]) {
			t.Errorf("time[%d] = %s, want %s", i, view.HistoryTimes[i], wantTimes[i])
		}
		if got := view.History[i]["cpu.percent"]; got != wantValues[i] {
			t.Errorf("value[%d] = %v, want %v", i, got, wantValues[i])
		}
	}
	if view.Report == nil || len(view.Report.Samples) != 0 {
		t.Fatal("stored report kept the buffered samples")
	}
}

func TestProtectHintDismissal(t *testing.T) {
	s, dir := openTest(t, time.Hour)
	p, _, err := s.CreateProject("port-1", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetProtectHintDismissed(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if !s.ProtectHintDismissed(p.ID) {
		t.Fatal("dismissal was not set")
	}
	reopened, err := Open(dir, testPepper, Options{KeyTTL: time.Hour, KeyRenewWindow: time.Hour / 3})
	if err != nil {
		t.Fatal(err)
	}
	if !reopened.ProtectHintDismissed(p.ID) {
		t.Fatal("dismissal did not survive reopen")
	}
	if err := reopened.SetProtect(p.ID, ProtectSettings{APIKey: "key", Host: "https://console"}); err != nil {
		t.Fatal(err)
	}
	if reopened.ProtectHintDismissed(p.ID) {
		t.Fatal("setting a key did not clear the dismissal")
	}
	if err := reopened.SetProtectHintDismissed(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := reopened.ClearProtect(p.ID); err != nil {
		t.Fatal(err)
	}
	if reopened.ProtectHintDismissed(p.ID) {
		t.Fatal("clearing the key did not clear the dismissal")
	}
}

func TestRenewKeepsShortKeyLifetime(t *testing.T) {
	s, _ := openTest(t, 90*24*time.Hour)
	project, _, err := s.CreateProject("short", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	project, token, err := s.AddKey(project.ID, "short", []string{apikey.ScopeReport}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	keyID, _, _ := apikey.Parse(token)
	var key *apikey.PublicKey
	for i := range project.Keys {
		if project.Keys[i].ID == keyID {
			key = &project.Keys[i]
			break
		}
	}
	if key == nil {
		t.Fatal("short key not found")
	}
	due := key.ExpiresAt.Add(-time.Hour)
	expiry, renewed := s.MaybeRenewExpiry(project.ID, keyID, due)
	if !renewed {
		t.Fatal("short key did not renew")
	}
	if expiry.After(due.Add(24*time.Hour + time.Minute)) {
		t.Fatalf("short key renewed to %v, want at most one original lifetime", expiry)
	}
}

func TestOlderReportDoesNotRefreshLiveness(t *testing.T) {
	s, _ := openTest(t, time.Hour)
	project, token, err := s.CreateProject("replay", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := s.Authenticate(token, time.Now(), apikey.ScopeReport)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	newer := info.DeviceInfo{Schema: info.SchemaV1, Kind: "diy-port", CollectedAt: now,
		Instance: info.Instance{ID: "p", Name: "p", Health: "ok"}}
	if err := s.RecordReport(project.ID, key.ID, newer, now); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Get(project.ID)
	stamp := after.LastReportAt
	older := newer
	older.CollectedAt = now.Add(-time.Hour)
	if err := s.RecordReport(project.ID, key.ID, older, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	again, _ := s.Get(project.ID)
	if again.LastReportAt == nil || stamp == nil || !again.LastReportAt.Equal(*stamp) {
		t.Fatalf("older report refreshed liveness: before=%v after=%v", stamp, again.LastReportAt)
	}
	if again.Report == nil || !again.Report.CollectedAt.Equal(now) {
		t.Fatalf("older report replaced the stored report: %+v", again.Report)
	}
}
