package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestAPIDeleteKeepsHostGuards(t *testing.T) {
	srv, st := testServer(t, 60, time.Now().UTC())
	host, _ := project(t, st, "host", "diy-host")
	dep, _ := project(t, st, "dep", "diy-port")
	if err := st.SetHost(dep.ID, host.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetHostInstall(dep.ID, &store.HostInstall{Kind: "diy-port", Instance: "main"}); err != nil {
		t.Fatal(err)
	}
	cookie := serve(srv.Handler(), httptest.NewRequest(http.MethodGet, "/csrf", nil)).Result().Cookies()[0]
	expect := func(id string, status int, code string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/projects/"+id, strings.NewReader(`{"confirm":true}`))
		req.AddCookie(cookie)
		req.Header.Set(csrfHeader, cookie.Value)
		rr := serve(srv.Handler(), req)
		if rr.Code != status || !strings.Contains(rr.Body.String(), code) {
			t.Fatalf("delete %s = %d %s, want %d %s", id, rr.Code, rr.Body.String(), status, code)
		}
	}

	expect(host.ID, http.StatusConflict, "host_in_use")
	expect(dep.ID, http.StatusConflict, "host_installed")

	// Once uninstalled and removed, the host can go too.
	if err := st.SetHostInstall(dep.ID, nil); err != nil {
		t.Fatal(err)
	}
	expect(dep.ID, http.StatusNoContent, "")
	expect(host.ID, http.StatusNoContent, "")
}
