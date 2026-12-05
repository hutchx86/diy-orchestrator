package web

import (
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hutchx86/diy-orchestrator/internal/enroll"
	"github.com/hutchx86/diy-orchestrator/internal/netpolicy"
)

//go:embed install/diy-port.sh
var diyPortInstall []byte

//go:embed install/diy-host.sh
var diyHostInstall []byte

//go:embed install/diy-key.sh
var diyKeyInstall []byte

//go:embed install/diy-sdwan.sh
var diySDWANInstall []byte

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
	rec, ok := s.cfg.Enroll.Redeem(token)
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

// handleQuickInstall serves the shell script referenced by the quick command.
// The script contains no secret; the token is passed as an argument.
func (s *Server) handleQuickInstall(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `inline; filename="diy-port-quick-install.sh"`)
	_, _ = w.Write(diyPortInstall)
}

func (s *Server) handleKeyInstall(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `inline; filename="diy-key-host-install.sh"`)
	_, _ = w.Write(diyKeyInstall)
}

func (s *Server) handleSDWANInstall(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `inline; filename="diy-sdwan-host-install.sh"`)
	_, _ = w.Write(diySDWANInstall)
}

func (s *Server) handleHostInstall(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `inline; filename="diy-host-install.sh"`)
	_, _ = w.Write(diyHostInstall)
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
	path := filepath.Join(s.cfg.HostBinDir, name)
	data, err := os.ReadFile(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = w.Write(data)
}

// quickInstallCommand builds the one line an operator runs on the target host.
func quickInstallCommand(base, token, console, name, parent, accel string, allowPlain bool) string {
	args := []string{
		"--orchestrator", base,
		"--token", token,
		"--console", console,
		"--name", name,
		"--accel", accel,
	}
	if parent != "" {
		args = append(args, "--parent-iface", parent)
	}
	if allowPlain && plaintextURL(base) {
		args = append(args, "--allow-plaintext")
	}
	quoted := make([]string, 0, len(args))
	for _, a := range args {
		quoted = append(quoted, shellQuote(a))
	}
	return "curl -fsSL " + shellQuote(base+"/install/diy-port.sh") +
		" | sudo sh -s -- " + strings.Join(quoted, " ")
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

// setupGuideURL returns the upstream setup instructions for a kind.
func setupGuideURL(kind string) string {
	switch kind {
	case "diy-port":
		return "https://github.com/hutchx86/diy-port#quick-start"
	case "diy-key", "diy-sdwan", "diy-switch", "diy-phone":
		return "https://github.com/hutchx86/" + kind
	}
	return ""
}

// validateQuickForm checks the install settings. The console is required
// only for diy-port; diy-key accepts one optionally and the caller clears it
// for diy-sdwan, which has none.
func validateQuickForm(kind, console, name, parent, accel string) error {
	switch {
	case console == "" && kind == "diy-port":
		return errors.New("console host is required for diy-port")
	case console != "" && !consoleHostPattern.MatchString(console):
		return errors.New("console host must be an IP address or hostname, optionally with a port")
	}
	if !instanceNamePattern.MatchString(name) {
		return errors.New("instance name must be 1 to 12 letters, digits, '-' or '_'")
	}
	if parent != "" && !consoleHostPattern.MatchString(parent) {
		return errors.New("parent interface contains unsupported characters")
	}
	switch accel {
	case "", "auto", "rknn", "edgetpu", "openvino", "cpu", "none":
	default:
		return fmt.Errorf("unknown accelerator %q", accel)
	}
	return nil
}
