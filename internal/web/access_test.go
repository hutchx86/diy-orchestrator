package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/authn"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestProjectGrantHighestWins(t *testing.T) {
	project := store.ProjectView{Access: []store.AccessGrant{
		{GroupID: "g1", Level: store.AccessView},
		{GroupID: "g2", Level: store.AccessEdit, CanDeploy: true},
		{UserID: "u1", Level: store.AccessDecommission},
		{UserID: "other", Level: store.AccessDecommission},
	}}
	p := authn.Principal{
		User:   authn.UserView{ID: "u1"},
		Groups: []authn.Group{{ID: "g1"}, {ID: "g2"}},
	}
	level, canDeploy := projectGrant(project, p)
	if level != store.AccessDecommission || !canDeploy {
		t.Fatalf("grant = %q deploy=%v, want decommission/true", level, canDeploy)
	}
	if !canProject(project, p, store.AccessEdit) || !canProject(project, p, store.AccessDecommission) {
		t.Fatal("hierarchical access was not applied")
	}
	other := authn.Principal{User: authn.UserView{ID: "u2"}}
	if canProject(project, other, store.AccessView) {
		t.Fatal("unrelated user got access")
	}
}

func TestProjectAccessFiltersListsAndRoutes(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	auth, err := authn.New(t.TempDir()+"/auth.json", bytes.Repeat([]byte{5}, 32), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	group, err := auth.CreateGroup("team-a", false)
	if err != nil {
		t.Fatal(err)
	}
	alice, err := auth.CreateUser("alice", "Alice", "alice@example.test", "alice-password-123", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.SetUserGroups(alice.ID, []string{group.ID}); err != nil {
		t.Fatal(err)
	}
	bob, err := auth.CreateUser("bob", "Bob", "bob@example.test", "bob-password-123", false, false)
	if err != nil {
		t.Fatal(err)
	}
	srv.cfg.Auth = auth
	srv.cfg.DevNoAuth = false

	alpha, _ := project(t, st, "alpha", "diy-port")
	beta, _ := project(t, st, "beta", "diy-key")
	gamma, _ := project(t, st, "gamma", "diy-switch")
	delta, _ := project(t, st, "delta", "diy-port")
	if err := st.SetProjectAccess(alpha.ID, []store.AccessGrant{{GroupID: group.ID, Level: store.AccessView}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectAccess(beta.ID, []store.AccessGrant{{UserID: alice.ID, Level: store.AccessEdit, CanDeploy: true}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectAccess(delta.ID, []store.AccessGrant{{UserID: bob.ID, Level: store.AccessView}}); err != nil {
		t.Fatal(err)
	}

	handler := srv.Handler()

	// Alice sees her group project and her direct project, never gamma.
	rr := requestAs(t, handler, auth, alice.ID, http.MethodGet, "/deployments", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("alice deployments = %d", rr.Code)
	}
	body := rr.Body.String()
	for _, want := range []string{"alpha", "beta"} {
		if !strings.Contains(body, want) {
			t.Errorf("alice deployment list missing %s", want)
		}
	}
	for _, hidden := range []string{"gamma", "delta"} {
		if strings.Contains(body, hidden) {
			t.Errorf("alice deployment list leaked %s", hidden)
		}
	}
	if strings.Contains(body, `href="/users"`) || strings.Contains(body, `href="/settings"`) {
		t.Error("non-admin nav exposed admin pages")
	}

	// Direct user grant reaches a user with no group.
	rr = requestAs(t, handler, auth, bob.ID, http.MethodGet, "/deployments/"+delta.ID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("bob direct grant detail = %d", rr.Code)
	}
	rr = requestAs(t, handler, auth, bob.ID, http.MethodGet, "/deployments/"+alpha.ID, nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("bob read another group's project = %d, want 404", rr.Code)
	}

	// Missing grants are masked, not shown as 403.
	rr = requestAs(t, handler, auth, alice.ID, http.MethodGet, "/deployments/"+gamma.ID, nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("alice read ungranted project = %d, want 404", rr.Code)
	}

	// View access cannot mutate; edit can reach the handler.
	rr = postAs(t, handler, auth, alice.ID, "/deployments/"+alpha.ID+"/keys", url.Values{"name": {"view"}})
	if rr.Code != http.StatusNotFound {
		t.Fatalf("view-only key create = %d, want 404", rr.Code)
	}
	rr = postAs(t, handler, auth, alice.ID, "/deployments/"+beta.ID+"/keys", url.Values{"name": {"edit"}})
	if rr.Code == http.StatusNotFound || rr.Code == http.StatusForbidden {
		t.Fatalf("edit key create = %d, want handler response", rr.Code)
	}

	// Admin pages and every project remain admin-only.
	rr = requestAs(t, handler, auth, alice.ID, http.MethodGet, "/users", nil)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("non-admin /users = %d, want 403", rr.Code)
	}
	rr = requestAs(t, handler, auth, alice.ID, http.MethodGet, "/groups", nil)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("non-admin /groups = %d, want 403", rr.Code)
	}
	rr = requestAs(t, handler, auth, "admin", http.MethodGet, "/users", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin /users = %d", rr.Code)
	}
	rr = requestAs(t, handler, auth, "admin", http.MethodGet, "/deployments/"+gamma.ID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin detail = %d", rr.Code)
	}

	// Fleet shows only accessible cards.
	rr = requestAs(t, handler, auth, alice.ID, http.MethodGet, "/", nil)
	body = rr.Body.String()
	if !strings.Contains(body, "alpha") || !strings.Contains(body, "beta") {
		t.Error("fleet lost accessible projects")
	}
	if strings.Contains(body, "gamma") || strings.Contains(body, "delta") {
		t.Error("fleet leaked another project")
	}

	// Admin grants a group, and the group member immediately sees the project.
	rr = postAs(t, handler, auth, "admin", "/deployments/"+gamma.ID+"/access", url.Values{
		"subject": {"group:" + group.ID}, "level": {"view"},
	})
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("grant access = %d: %s", rr.Code, rr.Body.String())
	}
	rr = requestAs(t, handler, auth, alice.ID, http.MethodGet, "/deployments/"+gamma.ID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("group grant did not open the project: %d", rr.Code)
	}
}

func TestUserGroupsPreserveOIDCMembership(t *testing.T) {
	srv, _ := testServer(t, 60, time.Now().UTC())
	auth, err := authn.New(t.TempDir()+"/auth.json", bytes.Repeat([]byte{4}, 32), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	uid, err := auth.ProvisionOIDC("sub-oidc", "oidc@example.test", "OIDC User", []string{"synced-team"}, true)
	if err != nil {
		t.Fatal(err)
	}
	local, err := auth.CreateGroup("local-team", false)
	if err != nil {
		t.Fatal(err)
	}
	srv.cfg.Auth = auth
	srv.cfg.DevNoAuth = false

	// The form only submits the local group. The OIDC membership must survive.
	rr := postAs(t, srv.Handler(), auth, "admin", "/users/"+uid+"/groups", url.Values{
		"groups": {local.ID},
	})
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("group update = %d: %s", rr.Code, rr.Body.String())
	}
	user, ok := auth.User(uid)
	if !ok {
		t.Fatal("user disappeared")
	}
	var names []string
	for _, g := range auth.Groups() {
		for _, gid := range user.Groups {
			if gid == g.ID {
				names = append(names, g.Name)
			}
		}
	}
	if !hasString(names, "synced-team") {
		t.Error("OIDC group membership was removed by the local form")
	}
	if !hasString(names, "local-team") {
		t.Error("local group membership was not added")
	}
}

func TestUserEnableAccountToggle(t *testing.T) {
	srv, _ := testServer(t, 60, time.Now().UTC())
	auth, err := authn.New(t.TempDir()+"/auth.json", bytes.Repeat([]byte{2}, 32), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	user, err := auth.CreateUser("toggle", "Toggle User", "toggle@example.test", "toggle-password-123", false, false)
	if err != nil {
		t.Fatal(err)
	}
	srv.cfg.Auth = auth
	srv.cfg.DevNoAuth = false
	handler := srv.Handler()

	// The unchecked toggle omits account_enabled, which must disable the account.
	rr := postAs(t, handler, auth, "admin", "/users/"+user.ID+"/update", url.Values{
		"name": {user.Name}, "email": {user.Email}, "account_toggle": {"1"},
	})
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("disable = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ := auth.User(user.ID)
	if !got.Disabled {
		t.Fatal("account was not disabled")
	}

	rr = postAs(t, handler, auth, "admin", "/users/"+user.ID+"/update", url.Values{
		"name": {user.Name}, "email": {user.Email}, "account_toggle": {"1"}, "account_enabled": {"on"},
	})
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("enable = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ = auth.User(user.ID)
	if got.Disabled {
		t.Fatal("account was not enabled")
	}
}

func requestAs(t *testing.T, handler http.Handler, auth *authn.Manager, userID, method, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	session, err := auth.NewSessionValue(userID, "")
	if err != nil {
		t.Fatal(err)
	}
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	req.AddCookie(&http.Cookie{Name: "diyo_session", Value: session})
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func postAs(t *testing.T, handler http.Handler, auth *authn.Manager, userID, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	session, err := auth.NewSessionValue(userID, "")
	if err != nil {
		t.Fatal(err)
	}
	csrfReq := httptest.NewRequest(http.MethodGet, "/csrf", nil)
	csrfReq.AddCookie(&http.Cookie{Name: "diyo_session", Value: session})
	csrfRR := httptest.NewRecorder()
	handler.ServeHTTP(csrfRR, csrfReq)
	var token struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(csrfRR.Body.Bytes(), &token); err != nil || token.Token == "" {
		t.Fatalf("csrf token: %v %s", err, csrfRR.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-CSRF-Token", token.Token)
	req.AddCookie(&http.Cookie{Name: "diyo_session", Value: session})
	for _, c := range csrfRR.Result().Cookies() {
		if c.Name == "diyo_csrf" {
			req.AddCookie(c)
		}
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func TestCannotDisableOrDeleteSelf(t *testing.T) {
	srv, _ := testServer(t, 60, time.Now().UTC())
	auth, err := authn.New(t.TempDir()+"/auth.json", bytes.Repeat([]byte{8}, 32), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	srv.cfg.Auth = auth
	srv.cfg.DevNoAuth = false
	admin := auth.Users()[0]
	handler := srv.Handler()

	rr := postAs(t, handler, auth, "admin", "/users/"+admin.ID+"/update", url.Values{
		"name": {admin.Name}, "email": {admin.Email}, "admin": {"on"}, "account_toggle": {"1"},
	})
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("self disable = %d", rr.Code)
	}
	got, ok := auth.User(admin.ID)
	if !ok || got.Disabled {
		t.Fatal("self account was disabled")
	}

	rr = postAs(t, handler, auth, "admin", "/users/"+admin.ID+"/delete", nil)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("self delete = %d", rr.Code)
	}
	if _, ok := auth.User(admin.ID); !ok {
		t.Fatal("self account was deleted")
	}
}

func TestOneTimeTokenBoundToActorAndProject(t *testing.T) {
	srv, st := testServer(t, 60, time.Now().UTC())
	project, _ := project(t, st, "alpha", "diy-key")
	token, err := srv.oneTime.stash(oneTimeItem{
		Action: "Secret", ProjectID: project.ID, Actor: "u_one",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := srv.oneTime.take(token, "u_two"); ok {
		t.Fatal("another actor consumed the token")
	}
	item, ok := srv.oneTime.take(token, "u_one")
	if !ok || item.ProjectID != project.ID {
		t.Fatalf("owner take = %+v %v", item, ok)
	}
}

func TestHostAssignmentRequiresHostGrant(t *testing.T) {
	now := time.Now().UTC()
	srv, st := testServer(t, 60, now)
	auth, err := authn.New(t.TempDir()+"/auth.json", bytes.Repeat([]byte{7}, 32), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	alice, err := auth.CreateUser("alice", "Alice", "alice@example.test", "alice-password-123", false, false)
	if err != nil {
		t.Fatal(err)
	}
	srv.cfg.Auth = auth
	srv.cfg.DevNoAuth = false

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
	if err := st.SetProjectAccess(dep.ID, []store.AccessGrant{{UserID: alice.ID, Level: store.AccessEdit, CanDeploy: true}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectAccess(hostA.ID, []store.AccessGrant{{UserID: alice.ID, Level: store.AccessView, CanDeploy: true}}); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	if rr := postAs(t, h, auth, alice.ID, "/deployments/"+dep.ID+"/host", url.Values{"host_id": {hostA.ID}}); rr.Code != http.StatusSeeOther {
		t.Fatalf("granted host assignment = %d", rr.Code)
	}
	if err := st.SetHost(dep.ID, ""); err != nil {
		t.Fatal(err)
	}
	if rr := postAs(t, h, auth, alice.ID, "/deployments/"+dep.ID+"/host", url.Values{"host_id": {hostB.ID}}); rr.Code != http.StatusNotFound {
		t.Fatalf("ungranted host assignment = %d, want 404", rr.Code)
	}
}
