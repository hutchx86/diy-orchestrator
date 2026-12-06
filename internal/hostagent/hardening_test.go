package hostagent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hardenedAgent(t *testing.T, endpoint string, allowPlain bool) *Agent {
	t.Helper()
	a, err := New(Config{
		Endpoint: endpoint, ReportKey: "report-key", ControlKey: "control-key",
		Hostname: "host-a", StateDir: t.TempDir(), AllowPlaintext: allowPlain,
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestPlaintextEndpointPolicy(t *testing.T) {
	if _, err := New(Config{
		Endpoint: "http://8.8.8.8:8099", ReportKey: "report-key", ControlKey: "control-key",
		Hostname: "host-a", StateDir: t.TempDir(),
	}); err == nil || !strings.Contains(err.Error(), "plaintext") {
		t.Fatalf("public http endpoint was accepted: %v", err)
	}
	if err := hardenedAgent(t, "http://8.8.8.8:8099", true).codeTransportAllowed(); err != nil {
		t.Fatalf("opted-in lab agent refused: %v", err)
	}
	if err := hardenedAgent(t, "https://orch.example", false).codeTransportAllowed(); err != nil {
		t.Fatalf("https agent refused: %v", err)
	}
	if err := hardenedAgent(t, "http://127.0.0.1:8097", false).codeTransportAllowed(); err != nil {
		t.Fatalf("loopback agent refused: %v", err)
	}
	if err := hardenedAgent(t, "http://10.0.0.5:8099", false).codeTransportAllowed(); err != nil { // leak-allow: test address
		t.Fatalf("private agent refused: %v", err)
	}
}

func TestPlaintextOptInPassesFlagToInstaller(t *testing.T) {
	// httptest listens on loopback, so mark the agent plaintext by hand.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /install/diy-port.sh", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$DEPLOY_OUT\"\n")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	a := hardenedAgent(t, srv.URL, true)
	a.plaintext = true
	out := filepath.Join(t.TempDir(), "args")
	t.Setenv("DEPLOY_OUT", out)
	res := a.execute(context.Background(), command{Action: "host.deploy", Params: withInstall(t, "diy-port", map[string]any{
		"project_id": "proj-1", "project_name": "p", "kind": "diy-port", "token": "diyoe_x", "console": "192.0.2.20",
	})})
	if res.Status != "succeeded" {
		t.Fatalf("deploy = %+v", res)
	}
	args, _ := os.ReadFile(out)
	if !strings.Contains(string(args), "--allow-plaintext") {
		t.Fatalf("installer args = %s", args)
	}
}

func TestAgentRefusesRedirects(t *testing.T) {
	var targetHits int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
	}))
	defer target.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	a := hardenedAgent(t, srv.URL, false)
	if _, err := a.download(srv.URL+"/redirect", 1024); err == nil {
		t.Fatal("redirect was followed")
	}
	if targetHits != 0 {
		t.Fatalf("redirect target received %d requests", targetHits)
	}
}

func TestProjectIDCannotEscapeStateDir(t *testing.T) {
	a := hardenedAgent(t, "https://orch.example", false)
	for _, action := range []string{"host.deploy", "host.undeploy"} {
		res := a.execute(context.Background(), command{Action: action, Params: map[string]any{
			"project_id": "../../etc/evil", "kind": "diy-port", "token": "diyoe_x", "console": "192.0.2.20",
		}})
		if res.Status != "failed" || !strings.Contains(res.Error, "project_id") {
			t.Fatalf("%s with traversal = %+v", action, res)
		}
	}
}

func TestSecondSDWANHubIsRefused(t *testing.T) {
	a := hardenedAgent(t, "https://orch.example", false)
	if err := a.saveDeployment(deploymentMarker{ProjectID: "hub-1", Kind: "diy-sdwan", Unit: "sdwand.service"}); err != nil {
		t.Fatal(err)
	}
	res := a.execute(context.Background(), command{Action: "host.deploy", Params: withInstall(t, "diy-sdwan", map[string]any{
		"project_id": "hub-2", "kind": "diy-sdwan", "token": "diyoe_x", "instance_name": "other",
	})})
	if res.Status != "failed" || !strings.Contains(res.Error, "hub-1") {
		t.Fatalf("second hub deploy = %+v", res)
	}
}

func TestStripOrchestratorEnvKeepsInstanceSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diykey.env")
	body := "DIYKEY_RAM_MODEL=small\nDIY_ORCHESTRATOR_KEY=secret\nDIYKEY_CONSOLE_HOST=192.0.2.1\nDIYKEY_CLIP=1\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stripOrchestratorEnv(path); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "DIYKEY_RAM_MODEL=small\nDIYKEY_CLIP=1\n" {
		t.Fatalf("env after strip = %q", got)
	}
	if err := os.WriteFile(path, []byte("DIY_ORCHESTRATOR_KEY=secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stripOrchestratorEnv(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("orchestrator-only env file was kept: %v", err)
	}
}

func TestDownloadRefusesOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Repeat("x", 100))
	}))
	defer srv.Close()
	a := hardenedAgent(t, srv.URL, false)
	if _, err := a.download(srv.URL, 99); err == nil {
		t.Fatal("a truncated download was accepted")
	}
	if data, err := a.download(srv.URL, 100); err != nil || len(data) != 100 {
		t.Fatalf("exact-size download = %d, %v", len(data), err)
	}
}
