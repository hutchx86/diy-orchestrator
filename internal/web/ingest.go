package web

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

const maxReportBytes = 256 << 10

func (s *Server) auditAuthFailure(r *http.Request, event string, fields map[string]any) {
	if s.authFailures != nil && !s.authFailures.allow("auth:"+remoteHost(r)) {
		return
	}
	s.cfg.Store.Audit(event, fields)
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeUnauthorized(w)
		return
	}
	now := s.now().UTC()
	project, key, err := s.cfg.Store.Authenticate(token, now, apikey.ScopeReport)
	if err != nil {
		id, _, _ := apikey.Parse(token)
		s.auditAuthFailure(r, "report_unauthorized", map[string]any{
			"remote": remoteHost(r), "key_id": id,
		})
		writeUnauthorized(w)
		return
	}
	if !s.limiter.allow(key.ID) {
		// Sampled, so a looping agent or a leaked key cannot rotate real
		// history out of the audit log.
		if s.authFailures.allow("limited:" + key.ID) {
			s.cfg.Store.Audit("report_rate_limited", map[string]any{
				"remote": remoteHost(r), "project_id": project.ID, "key_id": key.ID,
			})
		}
		w.Header().Set("Retry-After", "1")
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "too many reports for this key")
		return
	}
	if kind := projectKind(project); kind != "" {
		if problem := s.integrationProblem(kind); problem != nil {
			s.cfg.Store.Audit("report_integration_rejected", map[string]any{
				"project_id": project.ID, "kind": kind, "code": problem.Code, "remote": remoteHost(r),
			})
			problem.write(w)
			return
		}
	}
	if ct := strings.ToLower(r.Header.Get("Content-Type")); !strings.HasPrefix(ct, "application/json") {
		writeJSONError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxReportBytes)
	dec := json.NewDecoder(r.Body)
	var d info.DeviceInfo
	if err := dec.Decode(&d); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "report exceeds 256 KiB")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "request body is not valid JSON")
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", "request body must contain exactly one JSON object")
		return
	}
	if err := d.Validate(); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_report", err.Error())
		return
	}
	if problem := s.integrationProblem(d.Kind); problem != nil {
		s.cfg.Store.Audit("report_integration_rejected", map[string]any{
			"project_id": project.ID, "kind": problem.Kind, "code": problem.Code, "remote": remoteHost(r),
		})
		problem.write(w)
		return
	}

	s.cfg.Store.MaybeRenewExpiry(project.ID, key.ID, now)
	if d.CollectedAt.IsZero() {
		d.CollectedAt = now
	}
	if d.CollectedAt.After(now.Add(5 * time.Minute)) {
		writeJSONError(w, http.StatusBadRequest, "invalid_report", "collected_at is too far in the future")
		return
	}

	if err := s.cfg.Store.RecordReport(project.ID, key.ID, d, now); err != nil {
		switch {
		case errors.Is(err, store.ErrKindMismatch):
			writeJSONError(w, http.StatusConflict, "kind_mismatch", "report kind does not match the project kind")
		case errors.Is(err, store.ErrInvalid):
			writeJSONError(w, http.StatusBadRequest, "invalid_report", err.Error())
		default:
			log.Printf("web: record report for %s: %v", project.ID, err)
			writeJSONError(w, http.StatusInternalServerError, "internal", "failed to store report")
		}
		return
	}

	response := map[string]any{
		"accepted":    true,
		"project_id":  project.ID,
		"received_at": now,
	}
	if names := s.reportCameraNames(project); len(names) > 0 {
		response["camera_names"] = names
	}
	writeJSON(w, http.StatusAccepted, response)
}

func (s *Server) handleFleetJSON(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"schema":       "diy.orchestrator.fleet/v1",
		"generated_at": s.now().UTC(),
		"projects":     s.visibleDeploymentProjects(s.cfg.Store.Snapshot()),
	})
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects := s.cfg.Store.Snapshot()
	if r.URL.Query().Get("include_masked") != "1" {
		projects = s.loadedProjects(projects)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"schema":   "diy.orchestrator.projects/v1",
		"projects": projects,
	})
}

type createProjectRequest struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	TTLSeconds int    `json:"ttl_seconds"`
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req createProjectRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if problem := s.integrationProblem(req.Kind); problem != nil {
		problem.write(w)
		return
	}
	if !validTTLSeconds(req.TTLSeconds) {
		writeJSONError(w, http.StatusBadRequest, "invalid_ttl", "ttl_seconds must be between 0 and 365 days")
		return
	}
	project, key, err := s.cfg.Store.CreateProject(req.Name, req.Kind, durationSeconds(req.TTLSeconds))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"project":  project,
		"endpoint": s.reportEndpoint(r),
		"api_key":  key,
		"warning":  "Store this key now. It is not shown again.",
	})
}

type deleteProjectRequest struct {
	Confirm bool `json:"confirm"`
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	var req deleteProjectRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if !req.Confirm {
		writeJSONError(w, http.StatusBadRequest, "confirm_required", "confirm must be true")
		return
	}
	id := r.PathValue("id")
	// The same guards as the UI: neither a running install nor a host's
	// deployments may be orphaned.
	if project, ok := s.cfg.Store.Get(id); ok {
		if project.HostInstall != nil {
			writeJSONError(w, http.StatusConflict, "host_installed", "uninstall this deployment from its host before deleting it")
			return
		}
		if isHostProject(project) {
			for _, other := range s.cfg.Store.Snapshot() {
				if other.HostID == id {
					writeJSONError(w, http.StatusConflict, "host_in_use", "remove or reassign every deployment on this host before deleting it")
					return
				}
			}
		}
	}
	if err := s.cfg.Store.DeleteProject(id); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.cfg.Control.DeleteProject(id)
	s.invalidateProtect(id)
	w.WriteHeader(http.StatusNoContent)
}

type addKeyRequest struct {
	Name       string   `json:"name"`
	Scopes     []string `json:"scopes"`
	TTLSeconds int      `json:"ttl_seconds"`
}

func (s *Server) handleAddKey(w http.ResponseWriter, r *http.Request) {
	var req addKeyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if !validTTLSeconds(req.TTLSeconds) {
		writeJSONError(w, http.StatusBadRequest, "invalid_ttl", "ttl_seconds must be between 0 and 365 days")
		return
	}
	project, key, err := s.cfg.Store.AddKey(r.PathValue("id"), req.Name, req.Scopes, durationSeconds(req.TTLSeconds))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"project": project,
		"api_key": key,
		"warning": "Store this key now. It is not shown again.",
	})
}

func (s *Server) handleRevokeKey(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.Store.RevokeKey(r.PathValue("id"), r.PathValue("keyID")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

func (s *Server) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.Store.DeleteKey(r.PathValue("id"), r.PathValue("keyID")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

type rotateKeyRequest struct {
	TTLSeconds int `json:"ttl_seconds"`
}

func (s *Server) handleRotateKey(w http.ResponseWriter, r *http.Request) {
	var req rotateKeyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if !validTTLSeconds(req.TTLSeconds) {
		writeJSONError(w, http.StatusBadRequest, "invalid_ttl", "ttl_seconds must be between 0 and 365 days")
		return
	}
	project, key, err := s.cfg.Store.RotateKey(r.PathValue("id"), r.PathValue("keyID"), durationSeconds(req.TTLSeconds))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"project": project,
		"api_key": key,
		"warning": "Store this key now. It is not shown again.",
	})
}

func (s *Server) writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "not_found", "project or key not found")
	case errors.Is(err, store.ErrTooManyKeys):
		writeJSONError(w, http.StatusConflict, "too_many_keys", "too many active keys for this project")
	case errors.Is(err, store.ErrInvalid):
		writeJSONError(w, http.StatusBadRequest, "invalid", err.Error())
	case errors.Is(err, store.ErrUnauthorized):
		writeUnauthorized(w)
	default:
		log.Printf("web: store error: %v", err)
		writeJSONError(w, http.StatusInternalServerError, "internal", "store operation failed")
	}
}

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(h[len(prefix):])
	if token == "" {
		return "", false
	}
	return token, true
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="diy-orchestrator"`)
	writeJSONError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func durationSeconds(seconds int) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func validTTLSeconds(seconds int) bool {
	return seconds >= 0 && seconds <= 365*24*60*60
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	if err := dec.Decode(v); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("body must contain exactly one JSON object")
	}
	return nil
}
