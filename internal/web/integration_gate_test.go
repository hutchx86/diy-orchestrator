package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	alertstore "github.com/hutchx86/diy-orchestrator/internal/alerts"
	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/enroll"
)

func reportRequest(t *testing.T, token string, body []byte) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/report", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return req
}

func integrationErrorCode(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
			Kind string `json:"kind"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error: %v: %s", err, rr.Body.String())
	}
	return body.Error.Code
}

func TestReportRejectedWhenIntegrationNotLoaded(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	project, token := project(t, st, "port-1", "diy-port")
	if err := srv.integrations.SetEnabled("diy-port", false); err != nil {
		t.Fatal(err)
	}

	rr := serve(srv.Handler(), reportRequest(t, token, reportBody("diy-port", now)))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rr.Code, rr.Body.String())
	}
	if code := integrationErrorCode(t, rr); code != "integration_not_loaded" {
		t.Fatalf("code = %q, want integration_not_loaded", code)
	}
	stored, _ := st.Get(project.ID)
	if stored.LastReportAt != nil {
		t.Fatal("a report from an unloaded integration was stored")
	}

	if err := srv.integrations.SetEnabled("diy-port", true); err != nil {
		t.Fatal(err)
	}
	rr = serve(srv.Handler(), reportRequest(t, token, reportBody("diy-port", now)))
	if rr.Code != http.StatusAccepted {
		t.Fatalf("status after re-enable = %d, want 202: %s", rr.Code, rr.Body.String())
	}
}

func TestReportRejectedForUnknownIntegration(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	project, token := project(t, st, "other-1", "")

	rr := serve(srv.Handler(), reportRequest(t, token, reportBody("diy-unknown", now)))
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422: %s", rr.Code, rr.Body.String())
	}
	if code := integrationErrorCode(t, rr); code != "unknown_integration" {
		t.Fatalf("code = %q, want unknown_integration", code)
	}
	stored, _ := st.Get(project.ID)
	if stored.LastReportAt != nil {
		t.Fatal("a report from an unknown integration was stored")
	}
}

func TestControlRejectedWhenIntegrationNotLoaded(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	project, _ := project(t, st, "key-1", "diy-key")
	_, controlToken, err := st.AddKey(project.ID, "control", []string{apikey.ScopeControl}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.cfg.Control.Submit(project.ID, "diy-key", "host.reboot", nil, true, "test"); err != nil {
		t.Fatal(err)
	}
	if err := srv.integrations.SetEnabled("diy-key", false); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/commands", nil)
	req.Header.Set("Authorization", "Bearer "+controlToken)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rr.Code, rr.Body.String())
	}
	if code := integrationErrorCode(t, rr); code != "integration_not_loaded" {
		t.Fatalf("code = %q, want integration_not_loaded", code)
	}

	if err := srv.integrations.SetEnabled("diy-key", true); err != nil {
		t.Fatal(err)
	}
	rr = serve(srv.Handler(), req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status after re-enable = %d, want 200: %s", rr.Code, rr.Body.String())
	}
}

func TestEnrollmentRejectedWhenIntegrationNotLoaded(t *testing.T) {
	now := time.Now().UTC()
	srv, _ := testServer(t, 60, now)
	token, err := srv.cfg.Enroll.Issue(enroll.Record{
		ProjectID: "p1", ProjectName: "port-1", Kind: "diy-port",
		ReportKey: "report", ControlKey: "control",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.integrations.SetEnabled("diy-port", false); err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(`{"token":"` + token + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/enroll", body)
	req.Header.Set("Content-Type", "application/json")
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rr.Code, rr.Body.String())
	}
	if code := integrationErrorCode(t, rr); code != "integration_not_loaded" {
		t.Fatalf("code = %q, want integration_not_loaded", code)
	}
}

func TestCreateProjectRejectsUnloadedKind(t *testing.T) {
	now := time.Now().UTC()
	srv, _ := testServer(t, 60, now)
	if err := srv.integrations.SetEnabled("diy-port", false); err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(`{"name":"port-1","kind":"diy-port"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/projects", body)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	srv.handleCreateProject(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rr.Code, rr.Body.String())
	}
	if code := integrationErrorCode(t, rr); code != "integration_not_loaded" {
		t.Fatalf("code = %q, want integration_not_loaded", code)
	}
}

func TestAdminProjectAPIGate(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	project, _ := project(t, st, "key-1", "diy-key")
	if err := srv.integrations.SetEnabled("diy-key", false); err != nil {
		t.Fatal(err)
	}

	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := srv.requireLoadedProjectAPI(next)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/projects/"+project.ID+"/keys", nil)
	req.SetPathValue("id", project.ID)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rr.Code, rr.Body.String())
	}

	if err := srv.integrations.SetEnabled("diy-key", true); err != nil {
		t.Fatal(err)
	}
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("status after re-enable = %d, want 204", rr.Code)
	}
}

func TestHostDeployRejectsUnloadedKind(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	host, _ := project(t, st, "host-1", "diy-host")
	if err := srv.integrations.SetEnabled("diy-port", false); err != nil {
		t.Fatal(err)
	}
	_, err := srv.queueHostDeploy(host, hostDeployData{
		Kind: "diy-port", Name: "port-1", Instance: "main",
	}, "test")
	if err == nil || !strings.Contains(err.Error(), "not loaded") {
		t.Fatalf("err = %v, want integration_not_loaded message", err)
	}
}

func TestAlertsHiddenForUnloadedIntegration(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	alerts, err := alertstore.Open(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv.cfg.Alerts = alerts
	project(t, st, "port-1", "diy-port")

	// Create the alert while the integration is loaded.
	if body := get(t, srv, "/alerts").Body.String(); !strings.Contains(body, "port-1") {
		t.Fatal("expected an alert for the loaded integration")
	}
	if err := srv.integrations.SetEnabled("diy-port", false); err != nil {
		t.Fatal(err)
	}
	body := get(t, srv, "/alerts").Body.String()
	if strings.Contains(body, "port-1") {
		t.Fatalf("alert for an unloaded integration is still shown:\n%s", body)
	}
}
