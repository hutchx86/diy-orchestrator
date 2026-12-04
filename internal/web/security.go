package web

import (
	"net/http"
	"net/url"

	"github.com/hutchx86/diy-orchestrator/internal/authn"
)

type settingsData struct {
	baseData
	Auth   authn.Status
	Notice string
	Error  string
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	base := s.newBase(w, r, "Settings", "Administrator access, OIDC and local login.", "settings")
	data := settingsData{
		baseData: base,
		Notice:   r.URL.Query().Get("notice"),
		Error:    r.URL.Query().Get("error"),
	}
	if s.cfg.Auth != nil {
		data.Auth = s.cfg.Auth.Status()
	}
	s.render(w, "settings", data)
}

func (s *Server) handleSecurityPassword(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	if r.PostFormValue("password") != r.PostFormValue("confirm") {
		settingsError(w, r, "New passwords do not match.")
		return
	}
	if err := s.cfg.Auth.ChangePassword(r.PostFormValue("current"), r.PostFormValue("password")); err != nil {
		settingsError(w, r, err.Error())
		return
	}
	s.cfg.Store.Audit("local_password_changed", map[string]any{"actor": requestActor(r)})
	settingsNotice(w, r, "Local password updated.")
}

func (s *Server) handleSecurityOIDC(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	if s.cfg.Auth.Status().OIDCManaged {
		settingsError(w, r, "OIDC is managed by flags or environment variables.")
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	cfg := authn.OIDCConfig{
		IssuerURL:    r.PostFormValue("issuer"),
		ClientID:     r.PostFormValue("client_id"),
		ClientSecret: r.PostFormValue("client_secret"),
		RedirectURL:  r.PostFormValue("redirect_url"),
	}
	if err := s.cfg.Auth.SaveOIDC(cfg); err != nil {
		settingsError(w, r, err.Error())
		return
	}
	s.cfg.Store.Audit("oidc_settings_saved", map[string]any{"actor": requestActor(r)})
	settingsNotice(w, r, "OIDC settings saved. Restart diyorchestrator to activate them.")
}

func (s *Server) handleSecurityLocalLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	disabled := r.PostFormValue("disable_local") != ""
	if err := s.cfg.Auth.SetLocalDisabled(disabled, s.cfg.Auth.Status().OIDCActive); err != nil {
		settingsError(w, r, err.Error())
		return
	}
	event := "local_login_enabled"
	if disabled {
		event = "local_login_disabled"
	}
	s.cfg.Store.Audit(event, map[string]any{"actor": requestActor(r)})
	if disabled {
		settingsNotice(w, r, "Local login disabled. OIDC is now required for new sessions.")
	} else {
		settingsNotice(w, r, "Local login enabled.")
	}
}

func settingsNotice(w http.ResponseWriter, r *http.Request, msg string) {
	q := url.Values{"notice": {msg}}
	http.Redirect(w, r, "/settings?"+q.Encode(), http.StatusSeeOther)
}

func settingsError(w http.ResponseWriter, r *http.Request, msg string) {
	q := url.Values{"error": {msg}}
	http.Redirect(w, r, "/settings?"+q.Encode(), http.StatusSeeOther)
}
