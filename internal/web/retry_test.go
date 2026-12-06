package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRetryActionRendersOnlyForAdvertisingAgents(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)

	withRetry, _ := project(t, st, "port-retry", "diy-port")
	report := infoFrom(reportBody("diy-port", now))
	report.Capabilities = []string{"orchestrator.retry"}
	if err := st.RecordReport(withRetry.ID, withRetry.Keys[0].ID, report, now); err != nil {
		t.Fatal(err)
	}
	withoutRetry, _ := project(t, st, "port-plain", "diy-port")
	if err := st.RecordReport(withoutRetry.ID, withoutRetry.Keys[0].ID, infoFrom(reportBody("diy-port", now)), now); err != nil {
		t.Fatal(err)
	}

	page := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/deployments/"+withRetry.ID, nil)).Body.String()
	if !strings.Contains(page, "Retry now") {
		t.Fatalf("the advertising agent is missing the Retry now button:\n%s", page)
	}
	if !strings.Contains(page, `name="action" value="orchestrator.retry"`) {
		t.Fatalf("the retry action form is missing:\n%s", page)
	}

	plain := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/deployments/"+withoutRetry.ID, nil)).Body.String()
	if strings.Contains(plain, "orchestrator.retry") {
		t.Fatalf("a non-advertising agent shows the retry action:\n%s", plain)
	}
}
