package web

import (
	"net/http"
	"strconv"
	"strings"
)

// integrationProblem is a protocol-level refusal for a project whose
// integration is unknown or not loaded on this orchestrator.
type integrationProblem struct {
	Code       string
	Kind       string
	Message    string
	Status     int
	RetryAfter int
}

func (s *Server) integrationProblem(kind string) *integrationProblem {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		return nil
	}
	if !s.integrations.Registered(kind) {
		return &integrationProblem{
			Code:    "unknown_integration",
			Kind:    kind,
			Message: "the " + kind + " integration is not installed on this orchestrator",
			Status:  http.StatusUnprocessableEntity,
		}
	}
	if !s.integrations.Enabled(kind) {
		return &integrationProblem{
			Code:       "integration_not_loaded",
			Kind:       kind,
			Message:    "the " + kind + " integration is installed but not loaded on this orchestrator",
			Status:     http.StatusServiceUnavailable,
			RetryAfter: 60,
		}
	}
	return nil
}

func (p *integrationProblem) write(w http.ResponseWriter) {
	if p.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(p.RetryAfter))
	}
	writeJSON(w, p.Status, map[string]any{
		"error": map[string]any{
			"code":      p.Code,
			"message":   p.Message,
			"kind":      p.Kind,
			"retryable": p.RetryAfter > 0,
		},
	})
}

// requireLoadedProjectAPI blocks management of a project while its integration
// is not loaded. Deleting the project stays available for cleanup.
func (s *Server) requireLoadedProjectAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		project, ok := s.cfg.Store.Get(r.PathValue("id"))
		if !ok {
			writeJSONError(w, http.StatusNotFound, "not_found", "project not found")
			return
		}
		if kind := projectKind(project); kind != "" {
			if problem := s.integrationProblem(kind); problem != nil {
				problem.write(w)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
