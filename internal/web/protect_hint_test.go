package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/info"
)

func protectHintPage(t *testing.T, srv *Server, projectID string, cookies ...*http.Cookie) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/deployments/"+projectID, nil)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	return serve(srv.Handler(), req).Body.String()
}

func TestProtectHintDontRemind(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	p, _ := project(t, st, "port-1", "diy-port")
	d := infoFrom(reportBody("diy-port", now))
	d.Entities = []info.Entity{{ID: "cam-1", Kind: "camera", Health: "ok"}}
	if err := st.RecordReport(p.ID, p.Keys[0].ID, d, now); err != nil {
		t.Fatal(err)
	}
	if body := protectHintPage(t, srv, p.ID); !strings.Contains(body, "Don't remind me again") {
		t.Fatal("missing Protect hint")
	}
	csrf, cookie := csrfPair(t, srv.Handler())
	form := url.Values{"csrf": {csrf}, "mode": {"never"}}
	req := httptest.NewRequest(http.MethodPost, "/deployments/"+p.ID+"/protect-hint",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	if rr := serve(srv.Handler(), req); rr.Code != http.StatusSeeOther {
		t.Fatalf("dismiss = %d: %s", rr.Code, rr.Body.String())
	}
	if body := protectHintPage(t, srv, p.ID); strings.Contains(body, "Don't remind me again") {
		t.Fatal("Protect hint returned after a permanent dismissal")
	}
}

func TestProtectHintRemindLater(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	p, _ := project(t, st, "port-1", "diy-port")
	d := infoFrom(reportBody("diy-port", now))
	d.Entities = []info.Entity{{ID: "cam-1", Kind: "camera", Health: "ok"}}
	if err := st.RecordReport(p.ID, p.Keys[0].ID, d, now); err != nil {
		t.Fatal(err)
	}
	csrf, cookie := csrfPair(t, srv.Handler())
	form := url.Values{"csrf": {csrf}, "mode": {"later"}}
	req := httptest.NewRequest(http.MethodPost, "/deployments/"+p.ID+"/protect-hint",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rr := serve(srv.Handler(), req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("later = %d: %s", rr.Code, rr.Body.String())
	}
	cookies := rr.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no session cookie was set")
	}
	if body := protectHintPage(t, srv, p.ID, cookies[0]); strings.Contains(body, "Don't remind me again") {
		t.Fatal("Protect hint returned in the same session")
	}
	if body := protectHintPage(t, srv, p.ID); !strings.Contains(body, "Don't remind me again") {
		t.Fatal("Protect hint did not return without the session cookie")
	}
}
