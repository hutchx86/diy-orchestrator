package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func (s *Server) handleFleet(w http.ResponseWriter, r *http.Request) {
	projects := s.cfg.Store.Snapshot()
	devices, healthy, degraded, alerts := s.buildDevices(projects)
	base := s.newBase(w, r, "Fleet overview", fmt.Sprintf("%d projects enrolled", len(projects)), "fleet")
	base.DevicesCount = len(projects)
	base.AlertCount = alerts
	s.render(w, "fleet", fleetData{
		baseData:      base,
		HealthyCount:  healthy,
		DegradedCount: degraded,
		Devices:       devices,
	})
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	s.render(w, "projects", s.projectsData(w, r, s.cfg.Store.Snapshot(), ""))
}

func (s *Server) handleCreateProjectForm(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderNewSite(w, r, "import", "Could not read the form.")
		return
	}
	mode := r.PostFormValue("mode")
	if mode != "create" {
		mode = "import"
	}
	project, reportKey, err := s.cfg.Store.CreateProject(r.PostFormValue("name"), r.PostFormValue("kind"), 0)
	if err != nil {
		s.renderNewSite(w, r, mode, formError(err))
		return
	}
	_, controlKey, err := s.cfg.Store.AddKey(project.ID, "control", []string{apikey.ScopeControl}, 0)
	if err != nil {
		s.render(w, "projects", s.projectsData(w, r, s.cfg.Store.Snapshot(),
			"The site was created, but its control key could not be issued. Add one from the project row."))
		return
	}
	action := "Site imported"
	if mode == "create" {
		action = "Site created"
	}
	s.finishKey(w, r, oneTimeItem{
		Action:      action,
		ProjectName: project.Name,
		Kind:        project.Kind,
		Endpoint:    s.reportEndpoint(r),
		APIKey:      reportKey,
		ControlKey:  controlKey,
		Mode:        mode,
	})
}

func (s *Server) handleAddKeyForm(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.render(w, "projects", s.projectsData(w, r, s.cfg.Store.Snapshot(), "Could not read the form."))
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
		s.render(w, "projects", s.projectsData(w, r, s.cfg.Store.Snapshot(), formError(err)))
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
		s.render(w, "projects", s.projectsData(w, r, s.cfg.Store.Snapshot(), formError(err)))
		return
	}
	http.Redirect(w, r, "/projects", http.StatusSeeOther)
}

func (s *Server) handleCreated(w http.ResponseWriter, r *http.Request) {
	item, ok := s.oneTime.take(r.PathValue("token"))
	if !ok {
		s.render(w, "projects", s.projectsData(w, r, s.cfg.Store.Snapshot(),
			"This key link expired or was already used. Issue a new key."))
		return
	}
	projects := s.cfg.Store.Snapshot()
	_, _, _, alerts := s.buildDevices(projects)
	base := s.newBase(w, r, item.Action, item.ProjectName, "projects")
	base.BackURL = "/projects"
	base.DevicesCount = len(projects)
	base.AlertCount = alerts
	s.render(w, "created", createdData{
		baseData:    base,
		Action:      item.Action,
		ProjectName: item.ProjectName,
		Kind:        item.Kind,
		Endpoint:    item.Endpoint,
		APIKey:      item.APIKey,
		ControlKey:  item.ControlKey,
		Mode:        item.Mode,
	})
}

type newSiteData struct {
	baseData
	Mode  string
	Error string
}

func (s *Server) handleAddSite(w http.ResponseWriter, r *http.Request) {
	snapshot := s.cfg.Store.Snapshot()
	_, _, _, alerts := s.buildDevices(snapshot)
	base := s.newBase(w, r, "Add site", "Create a new deployment or import an existing daemon", "projects")
	base.BackURL = "/projects"
	base.DevicesCount = len(snapshot)
	base.AlertCount = alerts
	s.render(w, "add_site", base)
}

func (s *Server) handleNewSiteForm(w http.ResponseWriter, r *http.Request) {
	mode := "import"
	if strings.HasSuffix(r.URL.Path, "/create") {
		mode = "create"
	}
	s.renderNewSite(w, r, mode, "")
}

func (s *Server) renderNewSite(w http.ResponseWriter, r *http.Request, mode, errMsg string) {
	title := "Import existing site"
	subtitle := "Enroll a daemon that is already running"
	if mode == "create" {
		title = "Create new site"
		subtitle = "Issue keys for a new deployment"
	}
	snapshot := s.cfg.Store.Snapshot()
	_, _, _, alerts := s.buildDevices(snapshot)
	base := s.newBase(w, r, title, subtitle, "projects")
	base.BackURL = "/projects/new"
	base.DevicesCount = len(snapshot)
	base.AlertCount = alerts
	s.render(w, "new_site", newSiteData{baseData: base, Mode: mode, Error: errMsg})
}

func (s *Server) finishKey(w http.ResponseWriter, r *http.Request, item oneTimeItem) {
	token, err := s.oneTime.stash(item)
	if err != nil {
		http.Error(w, "could not prepare the key page", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/projects/created/"+token, http.StatusSeeOther)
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
		return "Check the name and kind: " + err.Error()
	case errors.Is(err, store.ErrTooManyKeys):
		return "This project already has the maximum number of active keys."
	case errors.Is(err, store.ErrNotFound):
		return "Project or key not found."
	default:
		return "The operation failed. Check the daemon log."
	}
}
