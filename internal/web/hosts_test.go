package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestHostInstallCommand(t *testing.T) {
	cmd := hostInstallCommand("https://orchestrator.example", "diyo_enroll_test", false)
	for _, want := range []string{"/install/diy-host.sh", "--orchestrator", "--token-file", "sudo sh"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("host install command missing %q: %s", want, cmd)
		}
	}
}

func TestIntegrationInstallersServed(t *testing.T) {
	now := time.Now().UTC()
	srv, _ := testServer(t, 60, now)
	for path, want := range map[string]string{
		"/install/diy-key.sh":   "diy-key instance",
		"/install/diy-sdwan.sh": "-manage-hub-wg",
	} {
		rr := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, path, nil))
		if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), want) {
			t.Fatalf("%s = %d: %s", path, rr.Code, rr.Body.String())
		}
	}
}

func TestHostAssetServedFromConfiguredDirectory(t *testing.T) {
	now := time.Now().UTC()
	srv, _ := testServer(t, 60, now)
	srv.cfg.HostBinDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(srv.cfg.HostBinDir, "diy-host-linux-amd64"), []byte("binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	rr := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/install/diy-host/diy-host-linux-amd64", nil))
	if rr.Code != http.StatusOK || rr.Body.String() != "binary" {
		t.Fatalf("asset = %d %q", rr.Code, rr.Body.String())
	}
	rr = serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/install/diy-host/../../etc/passwd", nil))
	if rr.Code == http.StatusOK {
		t.Fatal("path traversal was served")
	}
}

func TestHostUpdateButtonQueuesCommand(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	srv.cfg.HostBinDir = t.TempDir()
	p, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordReport(p.ID, p.Keys[0].ID, info.DeviceInfo{
		Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
		Instance:     info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
		Capabilities: []string{"host.update"},
		Metrics:      []info.Metric{{Key: "cpu.percent", Label: "CPU", Unit: "percent", Value: 12.0}},
	}, now); err != nil {
		t.Fatal(err)
	}
	page := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/hosts/"+p.ID, nil))
	if !strings.Contains(page.Body.String(), "Update host agent") {
		t.Fatal("host page has no update button")
	}
	if !strings.Contains(page.Body.String(), "usage-spark") {
		t.Fatal("host page has no usage history")
	}
	csrf, cookie := csrfPair(t, srv.Handler())
	req := httptest.NewRequest(http.MethodPost, "/hosts/"+p.ID+"/update", nil)
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(cookie)
	if rr := serve(srv.Handler(), req); rr.Code != http.StatusSeeOther {
		t.Fatalf("update = %d: %s", rr.Code, rr.Body.String())
	}
	list := srv.cfg.Control.List(p.ID, 10)
	if len(list) != 1 || list[0].Action != "host.update" {
		t.Fatalf("queued = %+v", list)
	}
}

func TestHostDeployQueuesCommandAndAssignsHost(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	host, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordReport(host.ID, host.Keys[0].ID, info.DeviceInfo{
		Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
		Instance:     info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
		Capabilities: []string{"host.deploy", "host.update"},
	}, now); err != nil {
		t.Fatal(err)
	}

	page := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/hosts/"+host.ID+"/deploy", nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Add deployment") {
		t.Fatalf("deploy form = %d: %s", page.Code, page.Body.String())
	}
	for _, kind := range []string{"diy-key", "diy-sdwan"} {
		if !strings.Contains(page.Body.String(), `value="`+kind+`"`) {
			t.Fatalf("deploy form does not offer %s", kind)
		}
	}

	csrf, cookie := csrfPair(t, srv.Handler())
	form := url.Values{
		"csrf":          {csrf},
		"kind":          {"diy-port"},
		"name":          {"port-2"},
		"console":       {"192.0.2.10"},
		"instance_name": {"main"},
		"accel":         {"auto"},
		"confirm":       {"yes"},
	}
	req := httptest.NewRequest(http.MethodPost, "/hosts/"+host.ID+"/deploy", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther || rr.Header().Get("Location") != "/hosts/"+host.ID+"?queued=host.deploy" {
		t.Fatalf("deploy = %d location=%q body=%s", rr.Code, rr.Header().Get("Location"), rr.Body.String())
	}

	var deployment store.ProjectView
	ok := false
	for _, p := range st.Snapshot() {
		if p.Name == "port-2" {
			deployment, ok = p, true
			break
		}
	}
	if !ok {
		t.Fatal("deployment was not created")
	}
	if deployment.Kind != "diy-port" || deployment.HostID != host.ID {
		t.Fatalf("deployment = %+v", deployment)
	}
	if deployment.Report != nil {
		t.Fatal("new deployment should not have a report yet")
	}
	controlKeys := 0
	for _, k := range deployment.Keys {
		for _, scope := range k.Scopes {
			if scope == "control:execute" {
				controlKeys++
			}
		}
	}
	if controlKeys != 1 {
		t.Fatalf("control keys = %d, want 1", controlKeys)
	}

	commands := srv.cfg.Control.List(host.ID, 10)
	if len(commands) != 1 || commands[0].Action != "host.deploy" {
		t.Fatalf("commands = %+v", commands)
	}
	if got := commands[0].Params["token"]; got != "[redacted]" {
		t.Fatalf("token param = %v, want redacted", got)
	}
	if got := commands[0].Params["project_id"]; got != deployment.ID {
		t.Fatalf("project_id param = %v, want %s", got, deployment.ID)
	}
	descriptor, ok := commands[0].Params["install"].(map[string]any)
	if !ok {
		t.Fatalf("install descriptor = %T, want object", commands[0].Params["install"])
	}
	if descriptor["console"] != "required" {
		t.Fatalf("install console = %v, want required", descriptor["console"])
	}
	hostSpec, ok := descriptor["host"].(map[string]any)
	if !ok || hostSpec["installer"] != "/install/diy-port.sh" {
		t.Fatalf("install host = %+v", descriptor["host"])
	}

	hostPage := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/hosts/"+host.ID+"?queued=host.deploy", nil))
	if !strings.Contains(hostPage.Body.String(), "Deployment queued") {
		t.Fatal("host page has no deploy notice")
	}
	if !strings.Contains(hostPage.Body.String(), "host.deploy") {
		t.Fatal("host page has no command history")
	}
}

func TestHostDeployRejectsMissingConfirmation(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	host, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordReport(host.ID, host.Keys[0].ID, info.DeviceInfo{
		Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
		Instance:     info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
		Capabilities: []string{"host.deploy"},
	}, now); err != nil {
		t.Fatal(err)
	}

	csrf, cookie := csrfPair(t, srv.Handler())
	form := url.Values{
		"csrf":          {csrf},
		"kind":          {"diy-port"},
		"name":          {"port-2"},
		"console":       {"192.0.2.10"},
		"instance_name": {"main"},
		"accel":         {"auto"},
	}
	req := httptest.NewRequest(http.MethodPost, "/hosts/"+host.ID+"/deploy", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Confirm") {
		t.Fatalf("unconfirmed deploy = %d: %s", rr.Code, rr.Body.String())
	}
	for _, p := range st.Snapshot() {
		if p.Name == "port-2" {
			t.Fatal("deployment was created without confirmation")
		}
	}
	if len(srv.cfg.Control.List(host.ID, 10)) != 0 {
		t.Fatal("command was queued without confirmation")
	}
}

func TestQuickDeploymentOnHostQueuesInstall(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	host, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordReport(host.ID, host.Keys[0].ID, info.DeviceInfo{
		Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
		Instance:     info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
		Capabilities: []string{"host.deploy"},
	}, now); err != nil {
		t.Fatal(err)
	}

	csrf, cookie := csrfPair(t, srv.Handler())
	form := url.Values{
		"csrf":          {csrf},
		"mode":          {"quick"},
		"name":          {"port-on-host"},
		"host_id":       {host.ID},
		"console":       {"192.0.2.20"},
		"instance_name": {"main"},
		"accel":         {"auto"},
	}
	req := httptest.NewRequest(http.MethodPost, "/setup/diy-port", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther || rr.Header().Get("Location") != "/hosts/"+host.ID+"?queued=host.deploy" {
		t.Fatalf("quick host deploy = %d location=%q body=%s", rr.Code, rr.Header().Get("Location"), rr.Body.String())
	}
	var deployment store.ProjectView
	ok := false
	for _, p := range st.Snapshot() {
		if p.Name == "port-on-host" {
			deployment, ok = p, true
			break
		}
	}
	if !ok || deployment.HostID != host.ID {
		t.Fatalf("deployment = %+v", deployment)
	}
	commands := srv.cfg.Control.List(host.ID, 10)
	if len(commands) != 1 || commands[0].Action != "host.deploy" {
		t.Fatalf("commands = %+v", commands)
	}
}

func TestManualDeploymentCanBeAssignedToHost(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	host, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}

	csrf, cookie := csrfPair(t, srv.Handler())
	form := url.Values{
		"csrf":    {csrf},
		"mode":    {"manual"},
		"name":    {"key-on-host"},
		"host_id": {host.ID},
	}
	req := httptest.NewRequest(http.MethodPost, "/setup/diy-key", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther || !strings.HasPrefix(rr.Header().Get("Location"), "/deployments/created/") {
		t.Fatalf("manual host create = %d location=%q body=%s", rr.Code, rr.Header().Get("Location"), rr.Body.String())
	}
	var deployment store.ProjectView
	ok := false
	for _, p := range st.Snapshot() {
		if p.Name == "key-on-host" {
			deployment, ok = p, true
			break
		}
	}
	if !ok || deployment.HostID != host.ID {
		t.Fatalf("deployment = %+v", deployment)
	}
	page := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/deployments/"+deployment.ID, nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `href="/hosts/`+host.ID+`"`) {
		t.Fatalf("deployment page has no host link: %d %s", page.Code, page.Body.String())
	}
}

func TestHostRenameAndDeleteGuard(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	host, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	dep, _, err := st.CreateProject("port-1", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetHost(dep.ID, host.ID); err != nil {
		t.Fatal(err)
	}
	page := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/hosts/"+host.ID+"/rename", nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Rename host") {
		t.Fatalf("rename form = %d: %s", page.Code, page.Body.String())
	}
	csrf, cookie := csrfPair(t, srv.Handler())

	form := url.Values{"csrf": {csrf}, "name": {"rack-1"}}
	req := httptest.NewRequest(http.MethodPost, "/hosts/"+host.ID+"/rename", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("rename = %d: %s", rr.Code, rr.Body.String())
	}
	if got, _ := st.Get(host.ID); got.Name != "rack-1" {
		t.Fatalf("host name = %q", got.Name)
	}

	form = url.Values{"csrf": {csrf}, "confirm_text": {"Delete"}}
	req = httptest.NewRequest(http.MethodPost, "/hosts/"+host.ID+"/delete", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther || !strings.Contains(rr.Header().Get("Location"), "error=") {
		t.Fatalf("guarded delete = %d location=%q", rr.Code, rr.Header().Get("Location"))
	}
	if _, ok := st.Get(host.ID); !ok {
		t.Fatal("host was deleted while a deployment was assigned")
	}

	if err := st.DeleteProject(dep.ID); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/hosts/"+host.ID+"/delete", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther || rr.Header().Get("Location") != "/hosts" {
		t.Fatalf("delete = %d location=%q", rr.Code, rr.Header().Get("Location"))
	}
	if _, ok := st.Get(host.ID); ok {
		t.Fatal("host still exists after delete")
	}
}

func TestHostRetryReissuesInstall(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	host, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	_, hostControl, err := st.AddKey(host.ID, "control", []string{apikey.ScopeControl}, 0)
	if err != nil {
		t.Fatal(err)
	}
	dep, _, err := st.CreateProject("port-1", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AddKey(dep.ID, "control", []string{apikey.ScopeControl}, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SetHost(dep.ID, host.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetHostInstall(dep.ID, &store.HostInstall{
		Kind: "diy-port", Console: "192.0.2.10", Instance: "main",
		Accel: "auto", QueuedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordReport(host.ID, host.Keys[0].ID, info.DeviceInfo{
		Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
		Instance:     info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
		Capabilities: []string{"host.deploy"},
	}, now); err != nil {
		t.Fatal(err)
	}
	page := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/hosts/"+host.ID, nil))
	if !strings.Contains(page.Body.String(), "Reinstall") {
		t.Fatal("host page has no reinstall button")
	}
	csrf, cookie := csrfPair(t, srv.Handler())
	form := url.Values{"csrf": {csrf}, "confirm": {"yes"}}
	req := httptest.NewRequest(http.MethodPost, "/hosts/"+host.ID+"/deployments/"+dep.ID+"/retry", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther || rr.Header().Get("Location") != "/hosts/"+host.ID+"?queued=host.deploy" {
		t.Fatalf("retry = %d location=%q body=%s", rr.Code, rr.Header().Get("Location"), rr.Body.String())
	}
	commands := srv.cfg.Control.List(host.ID, 10)
	if len(commands) != 1 || commands[0].Action != "host.deploy" {
		t.Fatalf("commands = %+v", commands)
	}
	got, _ := st.Get(dep.ID)
	active := map[string]int{}
	for _, key := range got.Keys {
		if key.RevokedAt != nil {
			continue
		}
		for _, scope := range key.Scopes {
			active[scope]++
		}
	}
	if active[apikey.ScopeReport] != 2 || active[apikey.ScopeControl] != 2 {
		t.Fatalf("active scopes after retry = %+v, want old and new keys active", active)
	}
	if _, ok := srv.cfg.Control.Next(host.ID); !ok {
		t.Fatal("retry command was not delivered")
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/commands/"+commands[0].ID+"/result",
		strings.NewReader(`{"status":"succeeded","result":{"deployed":true}}`))
	req.Header.Set("Authorization", "Bearer "+hostControl)
	req.Header.Set("Content-Type", "application/json")
	if rr := serve(srv.Handler(), req); rr.Code != http.StatusOK {
		t.Fatalf("result = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ = st.Get(dep.ID)
	active = map[string]int{}
	for _, key := range got.Keys {
		if key.RevokedAt != nil {
			continue
		}
		for _, scope := range key.Scopes {
			active[scope]++
		}
	}
	if active[apikey.ScopeReport] != 1 || active[apikey.ScopeControl] != 1 {
		t.Fatalf("active scopes after success = %+v, want one report and one control", active)
	}
}

func TestDeploymentHostReassignment(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	hostA, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	hostB, _, err := st.CreateProject("host-b", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	dep, _, err := st.CreateProject("port-1", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetHost(dep.ID, hostA.ID); err != nil {
		t.Fatal(err)
	}
	csrf, cookie := csrfPair(t, srv.Handler())
	form := url.Values{"csrf": {csrf}, "host_id": {hostB.ID}}
	req := httptest.NewRequest(http.MethodPost, "/deployments/"+dep.ID+"/host", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("reassign = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ := st.Get(dep.ID)
	if got.HostID != hostB.ID {
		t.Fatalf("host = %q, want %q", got.HostID, hostB.ID)
	}

	if err := st.SetHostInstall(dep.ID, &store.HostInstall{Kind: "diy-port", Instance: "main", QueuedAt: now}); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/deployments/"+dep.ID+"/host", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = serve(srv.Handler(), req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("host-installed reassign = %d, want 409", rr.Code)
	}
}

func TestHostUninstallQueuesCommand(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	host, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	dep, _, err := st.CreateProject("port-2", "diy-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetHost(dep.ID, host.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetHostInstall(dep.ID, &store.HostInstall{Kind: "diy-port", Instance: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordReport(host.ID, host.Keys[0].ID, info.DeviceInfo{
		Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
		Instance:     info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
		Capabilities: []string{"host.undeploy"},
	}, now); err != nil {
		t.Fatal(err)
	}

	csrf, cookie := csrfPair(t, srv.Handler())
	form := url.Values{"csrf": {csrf}, "confirm": {"yes"}}
	req := httptest.NewRequest(http.MethodPost, "/hosts/"+host.ID+"/deployments/"+dep.ID+"/uninstall", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther || rr.Header().Get("Location") != "/hosts/"+host.ID+"?queued=host.undeploy" {
		t.Fatalf("uninstall = %d location=%q body=%s", rr.Code, rr.Header().Get("Location"), rr.Body.String())
	}
	commands := srv.cfg.Control.List(host.ID, 10)
	if len(commands) != 1 || commands[0].Action != "host.undeploy" {
		t.Fatalf("commands = %+v", commands)
	}
	if got := commands[0].Params["project_id"]; got != dep.ID {
		t.Fatalf("project_id = %v, want %s", got, dep.ID)
	}
}

func TestHostsPageAndCreate(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	h := srv.Handler()

	rr := serve(h, httptest.NewRequest(http.MethodGet, "/hosts", nil))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "No hosts yet") {
		t.Fatalf("empty hosts page = %d: %s", rr.Code, rr.Body.String())
	}

	csrf, cookie := csrfPair(t, h)
	form := url.Values{"csrf": {csrf}, "name": {"lab-host"}}
	req := httptest.NewRequest(http.MethodPost, "/hosts/new", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr = serve(h, req)
	if rr.Code != http.StatusSeeOther || !strings.HasPrefix(rr.Header().Get("Location"), "/deployments/created/") {
		t.Fatalf("create host = %d location=%q", rr.Code, rr.Header().Get("Location"))
	}
	host, ok := st.Get("lab-host")
	if !ok {
		// Project IDs are generated; find by the name instead.
		for _, p := range st.Snapshot() {
			if p.Name == "lab-host" && p.Kind == "diy-host" {
				host, ok = p, true
			}
		}
	}
	if !ok || host.Kind != "diy-host" {
		t.Fatalf("host not created: %+v", host)
	}

	rr = serve(h, httptest.NewRequest(http.MethodGet, "/hosts", nil))
	if !strings.Contains(rr.Body.String(), "lab-host") {
		t.Error("hosts page does not list the new host")
	}
	if strings.Contains(serve(h, httptest.NewRequest(http.MethodGet, "/", nil)).Body.String(), "lab-host") {
		t.Error("host appeared as a deployment in the fleet")
	}
	rr = serve(h, httptest.NewRequest(http.MethodGet, "/deployments/"+host.ID, nil))
	if rr.Code != http.StatusSeeOther || rr.Header().Get("Location") != "/hosts/"+host.ID {
		t.Fatalf("host deployment page = %d location=%q", rr.Code, rr.Header().Get("Location"))
	}
}

func TestHostRetryButtonQueuesCommand(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	p, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordReport(p.ID, p.Keys[0].ID, info.DeviceInfo{
		Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
		Instance:     info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
		Capabilities: []string{"host.update", "orchestrator.retry"},
	}, now); err != nil {
		t.Fatal(err)
	}

	page := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/hosts/"+p.ID, nil))
	if !strings.Contains(page.Body.String(), "Retry now") {
		t.Fatalf("host page has no retry button:\n%s", page.Body.String())
	}
	csrf, cookie := csrfPair(t, srv.Handler())
	req := httptest.NewRequest(http.MethodPost, "/hosts/"+p.ID+"/retry", nil)
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther || !strings.Contains(rr.Header().Get("Location"), "queued=orchestrator.retry") {
		t.Fatalf("retry = %d %s", rr.Code, rr.Header().Get("Location"))
	}
	list := srv.cfg.Control.List(p.ID, 10)
	if len(list) != 1 || list[0].Action != "orchestrator.retry" {
		t.Fatalf("queued = %+v", list)
	}
}

func TestHostRetryButtonHiddenWithoutCapability(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	p, _, err := st.CreateProject("host-a", "diy-host", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordReport(p.ID, p.Keys[0].ID, info.DeviceInfo{
		Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
		Instance:     info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
		Capabilities: []string{"host.update"},
	}, now); err != nil {
		t.Fatal(err)
	}
	page := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/hosts/"+p.ID, nil))
	if strings.Contains(page.Body.String(), "Retry now") {
		t.Fatal("retry button is shown without the advertised capability")
	}
	req := httptest.NewRequest(http.MethodPost, "/hosts/"+p.ID+"/retry", nil)
	csrf, cookie := csrfPair(t, srv.Handler())
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(cookie)
	if rr := serve(srv.Handler(), req); rr.Code != http.StatusConflict {
		t.Fatalf("retry without capability = %d, want 409", rr.Code)
	}
}

func TestHostRoleLabels(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name       string
		role       string
		guest      string
		hypervisor string
		want       string
		class      string
	}{
		{"vm", "vm", "kvm", "", "VM · KVM", "info"},
		{"hypervisor", "hypervisor", "", "proxmox", "Hypervisor · Proxmox", "accent"},
		{"nested", "nested", "kvm", "libvirt", "Nested hypervisor · libvirt", "warn"},
		{"baremetal", "baremetal", "", "", "Bare metal", "muted"},
		{"unknown", "", "", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := store.ProjectView{
				Name: "host-a",
				Report: &info.DeviceInfo{
					Instance: info.Instance{Name: "host-a", Health: "ok"},
					States: []info.State{
						{Key: "host.role", Value: tc.role, Severity: "ok"},
						{Key: "host.guest", Value: tc.guest, Severity: "ok"},
						{Key: "host.hypervisor", Value: tc.hypervisor, Severity: "ok"},
					},
				},
			}
			v := hostViewFor(p, now, 0)
			if v.Role != tc.want || v.RoleClass != tc.class {
				t.Fatalf("role = %q class=%q, want %q/%q", v.Role, v.RoleClass, tc.want, tc.class)
			}
		})
	}
}

func TestHostsPageShowsRole(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	host, _ := project(t, st, "host-a", "diy-host")
	d := info.DeviceInfo{
		Schema: info.SchemaV1, CollectedAt: now, Kind: "diy-host",
		Instance: info.Instance{ID: "host-a", Name: "host-a", Health: "ok"},
		States: []info.State{
			{Key: "host.role", Value: "vm", Severity: "ok"},
			{Key: "host.guest", Value: "kvm", Severity: "ok"},
		},
	}
	if err := st.RecordReport(host.ID, host.Keys[0].ID, d, now); err != nil {
		t.Fatal(err)
	}
	body := get(t, srv, "/hosts").Body.String()
	if !strings.Contains(body, "VM · KVM") {
		t.Fatal("hosts page does not show the VM role")
	}
}
