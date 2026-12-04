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

	"github.com/hutchx86/diy-orchestrator/internal/info"
)

func TestHostInstallCommand(t *testing.T) {
	cmd := hostInstallCommand("https://orchestrator.example", "diyo_enroll_test")
	for _, want := range []string{"/install/diy-host.sh", "--orchestrator", "--token", "sudo sh"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("host install command missing %q: %s", want, cmd)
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
	if !strings.Contains(page.Body.String(), "Update host agent") {
		t.Fatal("host page has no update button")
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
}
