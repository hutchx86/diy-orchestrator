package web

import (
	"bytes"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/authn"
)

func TestSignOutFromConsole(t *testing.T) {
	srv, _ := testServer(t, 60, time.Now().UTC())
	auth, err := authn.New(t.TempDir()+"/auth.json", bytes.Repeat([]byte{3}, 32), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.SetPassword("admin", "a-long-test-password"); err != nil {
		t.Fatal(err)
	}
	srv.cfg.Auth = auth
	srv.cfg.DevNoAuth = false
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}

	csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`)
	read := func(resp *http.Response, err error) (int, string, string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, resp.Request.URL.Path, string(body)
	}
	token := func(body string) string {
		t.Helper()
		m := csrf.FindStringSubmatch(body)
		if m == nil {
			t.Fatal("page has no CSRF field")
		}
		return m[1]
	}

	_, _, login := read(client.Get(hs.URL + "/auth/login"))
	read(client.PostForm(hs.URL+"/auth/login", url.Values{
		"csrf": {token(login)}, "username": {"admin"}, "password": {"a-long-test-password"},
	}))
	_, _, home := read(client.Get(hs.URL + "/"))
	_, form, found := strings.Cut(home, `action="/auth/logout"`)
	if !found {
		t.Fatal("console has no sign out form")
	}

	if code, _, _ := read(client.PostForm(hs.URL+"/auth/logout", url.Values{"csrf": {"wrong"}})); code != http.StatusForbidden {
		t.Fatalf("logout with a bad token = %d, want 403", code)
	}
	code, path, _ := read(client.PostForm(hs.URL+"/auth/logout", url.Values{"csrf": {token(form)}}))
	if code != http.StatusOK || path != "/auth/login" {
		t.Fatalf("logout = %d at %s, want the login page", code, path)
	}
	if _, path, _ := read(client.Get(hs.URL + "/settings")); path != "/auth/login" {
		t.Fatalf("after logout /settings landed on %s", path)
	}
}
