package authn

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func testManager(t *testing.T) *Manager {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	m, err := New(filepath.Join(t.TempDir(), "auth.json"), key, false)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func getCSRFCookie(t *testing.T, h http.Handler, path string) *http.Cookie {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("%s = %d: %s", path, rr.Code, rr.Body.String())
	}
	for _, c := range rr.Result().Cookies() {
		if c.Name == csrfCookie {
			return c
		}
	}
	t.Fatal("auth CSRF cookie missing")
	return nil
}

func postForm(h http.Handler, path string, values url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestSetupThenLogin(t *testing.T) {
	m := testManager(t)
	h := m.Handler()
	cookie := getCSRFCookie(t, h, "/auth/setup")
	rr := postForm(h, "/auth/setup", url.Values{
		"csrf": {cookie.Value}, "username": {"admin"},
		"password": {"a-long-test-password"}, "confirm": {"a-long-test-password"},
	}, cookie)
	if rr.Code != http.StatusFound {
		t.Fatalf("setup = %d: %s", rr.Code, rr.Body.String())
	}
	if m.NeedsSetup() {
		t.Fatal("setup did not clear NeedsSetup")
	}
	if len(rr.Result().Cookies()) == 0 || rr.Result().Cookies()[0].Name != sessionCookie {
		t.Fatal("setup did not create a session")
	}

	// The setup page is no longer available once a credential exists.
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/auth/setup", nil))
	if rr.Code != http.StatusFound {
		t.Fatalf("setup after creation = %d, want redirect", rr.Code)
	}
}

func TestLoginAndMiddleware(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "a-long-test-password"); err != nil {
		t.Fatal(err)
	}
	h := m.Handler()
	cookie := getCSRFCookie(t, h, "/auth/login")
	rr := postForm(h, "/auth/login", url.Values{
		"csrf": {cookie.Value}, "username": {"admin"}, "password": {"a-long-test-password"},
	}, cookie)
	if rr.Code != http.StatusFound {
		t.Fatalf("login = %d: %s", rr.Code, rr.Body.String())
	}
	var session *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == sessionCookie {
			session = c
		}
	}
	if session == nil {
		t.Fatal("login did not create a session cookie")
	}

	protected := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	rr = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(session)
	protected.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("protected with session = %d", rr.Code)
	}

	rr = httptest.NewRecorder()
	protected.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if rr.Code != http.StatusFound {
		t.Fatalf("protected without session = %d, want redirect", rr.Code)
	}
}

func TestResetPreservesOIDC(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "a-long-test-password"); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveOIDC(OIDCConfig{
		IssuerURL: "https://issuer.example/", ClientID: "client",
		ClientSecret: "secret", RedirectURL: "https://orch.example/auth/callback",
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.ClearLocalPassword(); err != nil {
		t.Fatal(err)
	}
	st := m.Status()
	if !st.NeedsSetup || !st.OIDCConfigured || !st.OIDCSecretSet {
		t.Fatalf("status after reset = %+v", st)
	}
}

func TestLocalLoginDisableRequiresActiveOIDC(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "a-long-test-password"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetLocalDisabled(true, false); err == nil {
		t.Fatal("disabled local login without active OIDC")
	}
	m.SetOIDCActive(true)
	if err := m.SetLocalDisabled(true, true); err != nil {
		t.Fatal(err)
	}
	if !m.Status().LocalDisabled {
		t.Fatal("local login was not disabled")
	}
}

func TestPasswordHashRoundTrip(t *testing.T) {
	hash, err := hashPassword("a-long-test-password")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, "a-long-test-password") || !strings.HasPrefix(hash, "pbkdf2-sha256$") {
		t.Fatalf("hash = %q", hash)
	}
	if !verifyPassword(hash, "a-long-test-password") {
		t.Fatal("correct password failed")
	}
	if verifyPassword(hash, "wrong-password") {
		t.Fatal("wrong password accepted")
	}
	if verifyPassword("broken", "a-long-test-password") {
		t.Fatal("broken hash accepted")
	}
}
