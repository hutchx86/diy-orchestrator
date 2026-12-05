package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func (s *Server) handleFleet(w http.ResponseWriter, r *http.Request) {
	projects := integrationProjects(s.cfg.Store.Snapshot())
	devices, healthy, degraded, alerts := s.buildDevices(projects)
	disabled := 0
	for _, device := range devices {
		if device.Disabled {
			disabled++
		}
	}
	base := s.newBase(w, r, "Fleet overview", fmt.Sprintf("%d deployments enrolled", len(projects)), "fleet")
	base.DevicesCount = len(projects)
	base.AlertCount = alerts
	s.render(w, "fleet", fleetData{
		baseData:      base,
		HealthyCount:  healthy,
		DegradedCount: degraded,
		DisabledCount: disabled,
		Devices:       devices,
	})
}

func (s *Server) handleAddKeyForm(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderDeploymentError(w, r, "Could not read the form.")
		return
	}
	days, _ := strconv.Atoi(r.PostFormValue("ttl_days"))
	ttl := time.Duration(days) * 24 * time.Hour
	scopes := []string{apikey.ScopeReport}
	if r.PostFormValue("scope") == "control" {
		scopes = []string{apikey.ScopeControl}
	}
	project, key, err := s.cfg.Store.AddKey(r.PathValue("id"), r.PostFormValue("name"), scopes, ttl)
	if err != nil {
		s.renderDeploymentError(w, r, formError(err))
		return
	}
	action := "Key issued"
	if scopes[0] == apikey.ScopeControl {
		action = "Control key issued"
	}
	s.finishKey(w, r, oneTimeItem{
		Action:      action,
		ProjectName: project.Name,
		Kind:        project.Kind,
		Endpoint:    s.reportEndpoint(r),
		APIKey:      key,
	})
}

func (s *Server) handleRevokeKeyForm(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.Store.RevokeKey(r.PathValue("id"), r.PathValue("keyID")); err != nil {
		s.renderDeploymentError(w, r, formError(err))
		return
	}
	http.Redirect(w, r, "/deployments/"+r.PathValue("id"), http.StatusSeeOther)
}

func (s *Server) handleDeleteKeyForm(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.Store.DeleteKey(r.PathValue("id"), r.PathValue("keyID")); err != nil {
		s.renderDeploymentError(w, r, formError(err))
		return
	}
	http.Redirect(w, r, "/deployments/"+r.PathValue("id"), http.StatusSeeOther)
}

func (s *Server) handleDeleteDeployment(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.PostFormValue("confirm") != "1" || r.PostFormValue("confirm_text") != "Delete" {
		s.render(w, "deployment", s.deploymentPageData(w, r, project, "",
			"Type Delete before deleting this deployment."))
		return
	}
	if err := s.cfg.Store.DeleteProject(project.ID); err != nil {
		s.renderDeploymentError(w, r, formError(err))
		return
	}
	s.cfg.Control.DeleteProject(project.ID)
	s.invalidateProtect(project.ID)
	http.Redirect(w, r, "/deployments", http.StatusSeeOther)
}

type resultRevealData struct {
	baseData
	Action      string
	ProjectName string
	Result      string
}

func (s *Server) handleRevealResult(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	commandID := r.PathValue("cmdID")
	cmd, ok := s.cfg.Control.Get(project.ID, commandID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	result, err := s.cfg.Control.RevealResult(project.ID, commandID)
	if err != nil {
		s.render(w, "deployment", s.deploymentPageData(w, r, project, "", revealError(err)))
		return
	}
	token, err := s.oneTime.stash(oneTimeItem{
		Action:      "Secret result: " + cmd.Action,
		ProjectName: project.Name,
		ResultJSON:  jsonText(result),
	})
	if err != nil {
		http.Error(w, "could not prepare the result page", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/deployments/results/"+token, http.StatusSeeOther)
}

func (s *Server) handleResultPage(w http.ResponseWriter, r *http.Request) {
	item, ok := s.oneTime.take(r.PathValue("token"))
	if !ok {
		s.render(w, "deployments", s.deploymentsData(w, r, s.cfg.Store.Snapshot(),
			"This result was already shown or the link expired. Run the action again for a new one."))
		return
	}
	projects := s.cfg.Store.Snapshot()
	_, _, _, alerts := s.buildDevices(projects)
	base := s.newBase(w, r, item.Action, item.ProjectName, "deployments")
	base.BackURL = "/deployments"
	base.DevicesCount = len(projects)
	base.AlertCount = alerts
	s.render(w, "result_reveal", resultRevealData{
		baseData:    base,
		Action:      item.Action,
		ProjectName: item.ProjectName,
		Result:      item.ResultJSON,
	})
}

func revealError(err error) string {
	switch {
	case errors.Is(err, control.ErrAlreadyRevealed):
		return "This result was already revealed. Run the action again to generate a new one."
	case errors.Is(err, control.ErrNoSecretResult):
		return "This result has no secret to reveal."
	default:
		return "Could not reveal the result."
	}
}

// renderDeploymentError keeps key form errors on the deployment page, where
// the key controls live.
func (s *Server) renderDeploymentError(w http.ResponseWriter, r *http.Request, msg string) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.render(w, "deployment", s.deploymentPageData(w, r, project, "", msg))
}

func (s *Server) handleCreated(w http.ResponseWriter, r *http.Request) {
	item, ok := s.oneTime.take(r.PathValue("token"))
	if !ok {
		s.render(w, "deployments", s.deploymentsData(w, r, s.cfg.Store.Snapshot(),
			"This key link expired or was already used. Issue a new key."))
		return
	}
	projects := s.cfg.Store.Snapshot()
	_, _, _, alerts := s.buildDevices(projects)
	base := s.newBase(w, r, item.Action, item.ProjectName, "deployments")
	base.BackURL = "/deployments"
	base.DevicesCount = len(projects)
	base.AlertCount = alerts
	tokenExpires := ""
	if !item.TokenExpires.IsZero() {
		tokenExpires = item.TokenExpires.Format("2006-01-02 15:04 MST")
	}
	s.render(w, "created", createdData{
		baseData:     base,
		Action:       item.Action,
		ProjectName:  item.ProjectName,
		Kind:         item.Kind,
		Endpoint:     item.Endpoint,
		APIKey:       item.APIKey,
		ControlKey:   item.ControlKey,
		Mode:         item.Mode,
		Command:      item.Command,
		GuideURL:     item.GuideURL,
		Console:      item.Console,
		InstanceName: item.InstanceName,
		TokenExpires: tokenExpires,
	})
}

func (s *Server) finishKey(w http.ResponseWriter, r *http.Request, item oneTimeItem) {
	token, err := s.oneTime.stash(item)
	if err != nil {
		http.Error(w, "could not prepare the key page", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/deployments/created/"+token, http.StatusSeeOther)
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
	}
}

func formError(err error) string {
	switch {
	case errors.Is(err, store.ErrInvalid):
		return "Check the name and type: " + err.Error()
	case errors.Is(err, store.ErrTooManyKeys):
		return "This deployment already has the maximum number of active keys."
	case errors.Is(err, store.ErrNotFound):
		return "Deployment or key not found."
	default:
		return "The operation failed. Check the daemon log."
	}
}
