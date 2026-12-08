package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/enroll"
	"github.com/hutchx86/diy-orchestrator/internal/netpolicy"
)

const defaultReportInterval = 30

var (
	instanceNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,12}$`)
	consoleHostPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]{0,253}$`)
)

// handleEnroll exchanges a one-time enrollment token for the project keys. It
// is unauthenticated by design: the token is the credential.
func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow("enroll:" + remoteHost(r)) {
		w.Header().Set("Retry-After", "1")
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "too many enrollment attempts")
		return
	}

	var req struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	token := strings.TrimSpace(req.Token)
	if !strings.HasPrefix(token, enroll.Prefix) {
		s.enrollDenied(w, r)
		return
	}
	rec, ok := s.cfg.Enroll.Peek(token)
	if !ok {
		s.enrollDenied(w, r)
		return
	}
	if problem := s.integrationProblem(rec.Kind); problem != nil {
		s.cfg.Store.Audit("enroll_integration_rejected", map[string]any{
			"kind": rec.Kind, "code": problem.Code, "remote": remoteHost(r),
		})
		problem.write(w)
		return
	}
	rec, ok = s.cfg.Enroll.Redeem(token)
	if !ok {
		s.enrollDenied(w, r)
		return
	}

	base := s.baseURL(r)
	interval := rec.ReportInterval
	if interval <= 0 {
		interval = defaultReportInterval
	}
	s.cfg.Store.Audit("enroll_redeemed", map[string]any{
		"remote": remoteHost(r), "project_id": rec.ProjectID,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"schema":            "diy.enroll/v1",
		"project":           map[string]string{"id": rec.ProjectID, "name": rec.ProjectName, "kind": rec.Kind},
		"orchestrator":      base,
		"report_endpoint":   base + "/api/v1/report",
		"commands_endpoint": base + "/api/v1/commands",
		"report_key":        rec.ReportKey,
		"control_key":       rec.ControlKey,
		"interval_seconds":  interval,
	})
}

func (s *Server) enrollDenied(w http.ResponseWriter, r *http.Request) {
	s.cfg.Store.Audit("enroll_denied", map[string]any{"remote": remoteHost(r)})
	writeJSONError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired enrollment token")
}

var hostAssets = map[string]string{
	"diy-host-linux-amd64":         "application/octet-stream",
	"diy-host-linux-amd64.sha256":  "text/plain; charset=utf-8",
	"diy-host-linux-arm64":         "application/octet-stream",
	"diy-host-linux-arm64.sha256":  "text/plain; charset=utf-8",
	"diy-host-linux-armv7":         "application/octet-stream",
	"diy-host-linux-armv7.sha256":  "text/plain; charset=utf-8",
	"diy-host-darwin-amd64":        "application/octet-stream",
	"diy-host-darwin-amd64.sha256": "text/plain; charset=utf-8",
	"diy-host-darwin-arm64":        "application/octet-stream",
	"diy-host-darwin-arm64.sha256": "text/plain; charset=utf-8",
}

func (s *Server) handleHostAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("asset")
	contentType, ok := hostAssets[name]
	if !ok || s.cfg.HostBinDir == "" {
		http.NotFound(w, r)
		return
	}
	if !s.limiter.allow("asset:" + remoteHost(r)) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "too many asset requests", http.StatusTooManyRequests)
		return
	}
	path := filepath.Join(s.cfg.HostBinDir, name)
	file, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(w, r, name, info.ModTime(), file)
}

// quickInstallCommand builds the one line an operator runs on the target host.
func quickInstallCommand(install integrations.Install, base, token, console, name, parent, accel string, allowPlain bool) string {
	args := []string{"--orchestrator", base, "--name", name}
	if install.Console != integrations.ConsoleIgnored && console != "" {
		args = append(args, "--console", console)
	}
	if install.Parent && parent != "" {
		args = append(args, "--parent-iface", parent)
	}
	if install.Accel && accel != "" {
		args = append(args, "--accel", accel)
	}
	if allowPlain && plaintextURL(base) {
		args = append(args, "--allow-plaintext")
	}
	quoted := make([]string, 0, len(args))
	for _, a := range args {
		quoted = append(quoted, shellQuote(a))
	}
	return "umask 077; TOKEN_FILE=$(mktemp); printf '%s' " + shellQuote(token) + " > \"$TOKEN_FILE\"; " +
		"curl -fsSL " + shellQuote(base+"/install/"+install.ScriptName) +
		" | sudo sh -s -- " + strings.Join(quoted, " ") + " --token-file \"$TOKEN_FILE\"" +
		"; rc=$?; rm -f \"$TOKEN_FILE\"; exit $rc"
}

// plaintextURL reports whether base needs an explicit plaintext opt-in.
func plaintextURL(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" {
		return false
	}
	return !netpolicy.PlaintextHostAllowed(u.Hostname())
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// validateQuickForm checks the install settings against the integration's
// installer support. Unsupported fields are ignored.
func validateQuickForm(install integrations.Install, console, name, parent, accel string) error {
	if install.Console == integrations.ConsoleIgnored {
		console = ""
	}
	switch {
	case console == "" && install.Console == integrations.ConsoleRequired:
		return errors.New("console host is required")
	case console != "" && !consoleHostPattern.MatchString(console):
		return errors.New("console host must be an IP address or hostname, optionally with a port")
	}
	if !instanceNamePattern.MatchString(name) {
		return errors.New("instance name must be 1 to 12 letters, digits, '-' or '_'")
	}
	if install.Parent && parent != "" && !consoleHostPattern.MatchString(parent) {
		return errors.New("parent interface contains unsupported characters")
	}
	if install.Accel {
		switch accel {
		case "", "auto", "rknn", "edgetpu", "openvino", "cpu", "none":
		default:
			return fmt.Errorf("unknown accelerator %q", accel)
		}
	}
	return nil
}
