package web

import (
	"log"
	"net/http"
	"strings"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/enroll"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

// deploymentType describes one integration as the user sees it.
type deploymentType = integrations.Metadata

// otherDeploymentType is the fallback for a daemon that is not in the catalog.
var otherDeploymentType = deploymentType{
	Kind: "", Path: "other", Name: "Other", Mark: "??", Class: "k-other",
	Summary:      "A diy-suite daemon that is not listed. Enter its registered kind, or leave it blank to accept the first report.",
	Requirements: "The kind must be installed on this orchestrator. Leave it blank to pin the first accepted report.",
	Order:        1000,
	GroupOrder:   1000,
}

func (s *Server) deploymentType(path string) (deploymentType, bool) {
	if typ, ok := s.integrations.ByPath(path); ok {
		return typ, true
	}
	if path == "other" {
		return otherDeploymentType, true
	}
	return deploymentType{}, false
}

func (s *Server) integrationTypes() []deploymentType {
	return append(s.integrations.Types(), otherDeploymentType)
}

// integrationDisabled reports whether a kind is registered but not loaded.
// Unknown and empty kinds are not considered disabled.
func (s *Server) integrationDisabled(kind string) bool {
	return kind != "" && s.integrations.Registered(kind) && !s.integrations.Enabled(kind)
}

func (s *Server) kindLoaded(kind string) bool {
	return !s.integrationDisabled(kind)
}

// visibleDeploymentProjects drops host projects and deployments whose
// integration is not loaded. The latter are not shown anywhere in the UI.
func (s *Server) visibleDeploymentProjects(projects []store.ProjectView) []store.ProjectView {
	out := make([]store.ProjectView, 0, len(projects))
	for _, project := range projects {
		if isHostProject(project) || s.integrationDisabled(projectKind(project)) {
			continue
		}
		out = append(out, project)
	}
	return out
}

func (s *Server) visibleDeploymentCount(r *http.Request) int {
	return len(s.accessibleProjects(r, s.visibleDeploymentProjects(s.cfg.Store.Snapshot())))
}

type deploymentTypeView struct {
	deploymentType
	Count int
}

type deploymentTypesData struct {
	baseData
	Types []deploymentTypeView
	Error string
}

type deploymentTypePage struct {
	baseData
	Type deploymentType
}

type deploymentFormData struct {
	baseData
	Type        deploymentType
	Mode        string
	Error       string
	HostManager bool
	Hosts       []hostOption
	HostID      string
	Name        string
	Console     string
	Instance    string
	Parent      string
	Accel       string
}

type hostOption struct {
	ID     string
	Name   string
	Deploy bool
}

func (s *Server) handleDeployments(w http.ResponseWriter, r *http.Request) {
	s.render(w, "deployments", s.deploymentsData(w, r, integrationProjects(s.cfg.Store.Snapshot()), ""))
}

func (s *Server) handleDeploymentTypes(w http.ResponseWriter, r *http.Request) {
	snapshot := s.cfg.Store.Snapshot()
	counts := s.deploymentCounts(snapshot)
	allTypes := s.integrationTypes()
	types := make([]deploymentTypeView, 0, len(allTypes))
	for _, t := range allTypes {
		types = append(types, deploymentTypeView{deploymentType: t, Count: counts[t.Path]})
	}
	s.buildDevices(snapshot)
	base := s.newBase(w, r, "New deployment", "Choose the diy-suite project to deploy", "deployments")
	base.BackURL = "/deployments"
	base.DevicesCount = s.visibleDeploymentCount(r)
	s.render(w, "deployment_types", deploymentTypesData{baseData: base, Types: types})
}

func (s *Server) handleDeploymentType(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("mode") != "" {
		s.handleDeploymentForm(w, r)
		return
	}
	typ, ok := s.deploymentType(r.PathValue("kind"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	snapshot := s.cfg.Store.Snapshot()
	s.buildDevices(snapshot)
	base := s.newBase(w, r, typ.Name, typ.Summary, "deployments")
	base.BackURL = "/deployments/new"
	base.DevicesCount = s.visibleDeploymentCount(r)
	s.render(w, "deployment_type", deploymentTypePage{baseData: base, Type: typ})
}

func (s *Server) handleDeploymentForm(w http.ResponseWriter, r *http.Request) {
	typ, mode, ok := s.deploymentTarget(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if mode == "quick" && !typ.Quick {
		http.Redirect(w, r, "/setup/"+typ.Path, http.StatusSeeOther)
		return
	}
	s.renderDeploymentForm(w, r, deploymentFormData{
		Type: typ, Mode: mode, Instance: "main", Accel: "auto",
	})
}

func (s *Server) handleCreateDeployment(w http.ResponseWriter, r *http.Request) {
	typ, mode, ok := s.deploymentTarget(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if mode == "quick" {
		if !typ.Quick {
			http.NotFound(w, r)
			return
		}
		s.handleQuickCreate(w, r, typ)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderDeploymentForm(w, r, deploymentFormData{
			Type: typ, Mode: mode, Error: "Could not read the form.", Name: r.PostFormValue("name"),
			Instance: "main", Accel: "auto",
		})
		return
	}
	hostID := strings.TrimSpace(r.PostFormValue("host_id"))
	kind := typ.Kind
	if kind == "" {
		kind = strings.TrimSpace(r.PostFormValue("kind"))
	}
	if kind != "" {
		if problem := s.integrationProblem(kind); problem != nil {
			s.renderDeploymentForm(w, r, deploymentFormData{
				Type: typ, Mode: mode, Error: problem.Message,
				Name: r.PostFormValue("name"), Instance: "main", Accel: "auto",
			})
			return
		}
	}
	if hostID != "" && !s.hostManagerEnabled() {
		s.renderDeploymentForm(w, r, deploymentFormData{
			Type: typ, Mode: mode, Error: "The host manager is disabled. Enable it in Settings, or leave Host blank.",
			HostID: hostID, Name: r.PostFormValue("name"), Instance: "main", Accel: "auto",
		})
		return
	}
	if hostID != "" {
		host, ok := s.cfg.Store.Get(hostID)
		if !ok || !isHostProject(host) || !s.canDeployToHost(r, host) {
			s.renderDeploymentForm(w, r, deploymentFormData{
				Type: typ, Mode: mode, Error: "Choose a host you can deploy to.",
				HostID: hostID, Name: r.PostFormValue("name"), Instance: "main", Accel: "auto",
			})
			return
		}
	}
	project, reportKey, err := s.cfg.Store.CreateProject(r.PostFormValue("name"), kind, 0)
	if err != nil {
		s.renderDeploymentForm(w, r, deploymentFormData{
			Type: typ, Mode: mode, Error: formError(err), HostID: hostID,
			Name: r.PostFormValue("name"), Instance: "main", Accel: "auto",
		})
		return
	}
	_, controlKey, err := s.cfg.Store.AddKey(project.ID, "control", []string{apikey.ScopeControl}, 0)
	if err != nil {
		s.render(w, "deployments", s.deploymentsData(w, r, s.cfg.Store.Snapshot(),
			"The deployment was created, but its control key could not be issued. Add one from the deployment row."))
		return
	}
	if hostID != "" {
		if err := s.cfg.Store.SetHost(project.ID, hostID); err != nil {
			if delErr := s.cfg.Store.DeleteProject(project.ID); delErr != nil {
				log.Printf("web: clean up deployment %s after host assignment failed: %v", project.ID, delErr)
			}
			s.renderDeploymentForm(w, r, deploymentFormData{
				Type: typ, Mode: mode, Error: "The selected host does not exist.", HostID: hostID,
				Name: r.PostFormValue("name"), Instance: "main", Accel: "auto",
			})
			return
		}
	}
	action := "Deployment imported"
	if mode == "manual" {
		action = "Deployment created"
	}
	guide := typ.GuideURL
	if guide == "" {
		guide = s.integrations.GuideURL(project.Kind)
	}
	s.finishKey(w, r, oneTimeItem{
		Action:      action,
		ProjectID:   project.ID,
		ProjectName: project.Name,
		Kind:        project.Kind,
		Endpoint:    s.reportEndpoint(r),
		APIKey:      reportKey,
		ControlKey:  controlKey,
		Mode:        mode,
		GuideURL:    guide,
	})
}

func (s *Server) handleQuickCreate(w http.ResponseWriter, r *http.Request, typ deploymentType) {
	console := strings.TrimSpace(r.PostFormValue("console"))
	instance := strings.TrimSpace(r.PostFormValue("instance_name"))
	parent := strings.TrimSpace(r.PostFormValue("parent_iface"))
	accel := r.PostFormValue("accel")
	hostID := strings.TrimSpace(r.PostFormValue("host_id"))
	if instance == "" {
		instance = "main"
	}
	if accel == "" {
		accel = "auto"
	}
	data := deploymentFormData{
		Type: typ, Mode: "quick", HostID: hostID, Name: strings.TrimSpace(r.PostFormValue("name")),
		Console: console, Instance: instance, Parent: parent, Accel: accel,
	}
	if hostID != "" && !s.hostManagerEnabled() {
		data.Error = "The host manager is disabled. Enable it in Settings, or leave Host blank to get an install command."
		s.renderDeploymentForm(w, r, data)
		return
	}
	install, ok := s.integrations.Install(typ.Kind)
	if !ok {
		data.Error = "This integration has no installer."
		s.renderDeploymentForm(w, r, data)
		return
	}
	if strings.TrimSpace(install.ScriptName) == "" {
		data.Error = "This integration has no install script."
		s.renderDeploymentForm(w, r, data)
		return
	}
	if install.Console == integrations.ConsoleIgnored {
		console = ""
	}
	if err := validateQuickForm(install, console, instance, parent, accel); err != nil {
		data.Error = err.Error()
		s.renderDeploymentForm(w, r, data)
		return
	}
	if hostID != "" {
		host, ok := s.cfg.Store.Get(hostID)
		if !ok || !isHostProject(host) {
			data.Error = "The selected host does not exist."
			s.renderDeploymentForm(w, r, data)
			return
		}
		if !hasCapability(host, "host.deploy") {
			data.Error = "The selected host has not advertised host.deploy. Update its agent first."
			s.renderDeploymentForm(w, r, data)
			return
		}
		if _, err := s.queueHostDeploy(host, hostDeployData{
			Name:     strings.TrimSpace(r.PostFormValue("name")),
			Kind:     typ.Kind,
			Console:  console,
			Instance: instance,
			Parent:   parent,
			Accel:    accel,
		}, requestActor(r)); err != nil {
			data.Error = err.Error()
			s.renderDeploymentForm(w, r, data)
			return
		}
		http.Redirect(w, r, "/hosts/"+host.ID+"?queued=host.deploy", http.StatusSeeOther)
		return
	}

	project, reportKey, err := s.cfg.Store.CreateProject(r.PostFormValue("name"), typ.Kind, 0)
	if err != nil {
		data.Error = formError(err)
		s.renderDeploymentForm(w, r, data)
		return
	}
	_, controlKey, err := s.cfg.Store.AddKey(project.ID, "control", []string{apikey.ScopeControl}, 0)
	if err != nil {
		s.render(w, "deployments", s.deploymentsData(w, r, s.cfg.Store.Snapshot(),
			"The deployment was created, but its control key could not be issued. Add one from the deployment row."))
		return
	}
	token, err := s.cfg.Enroll.Issue(enroll.Record{
		ProjectID:      project.ID,
		ProjectName:    project.Name,
		Kind:           project.Kind,
		ReportKey:      reportKey,
		ControlKey:     controlKey,
		ReportInterval: defaultReportInterval,
	})
	if err != nil {
		s.render(w, "deployments", s.deploymentsData(w, r, s.cfg.Store.Snapshot(),
			"The deployment was created, but the install command could not be prepared. Create another one or import this one."))
		return
	}
	s.cfg.Store.Audit("enroll_issued", map[string]any{
		"project_id": project.ID, "remote": remoteHost(r),
	})
	s.finishKey(w, r, oneTimeItem{
		Action:       "Quick install ready",
		ProjectID:    project.ID,
		ProjectName:  project.Name,
		Kind:         project.Kind,
		Mode:         "quick",
		Command:      quickInstallCommand(install, s.baseURL(r), token, console, instance, parent, accel, s.cfg.AllowPlaintext),
		GuideURL:     typ.GuideURL,
		Console:      console,
		InstanceName: instance,
		TokenExpires: s.cfg.Enroll.ExpiresAt(s.now()),
	})
}

func (s *Server) renderDeploymentForm(w http.ResponseWriter, r *http.Request, data deploymentFormData) {
	if data.Instance == "" {
		data.Instance = "main"
	}
	if data.Accel == "" {
		data.Accel = "auto"
	}
	title := "Manual install: " + data.Type.Name
	subtitle := "Issue keys, then install the agent on the target host"
	switch data.Mode {
	case "quick":
		title = "Quick install: " + data.Type.Name
		subtitle = "One command installs and enrolls the deployment"
	case "import":
		title = "Import existing: " + data.Type.Name
		subtitle = "Enroll a daemon that is already running"
	}
	snapshot := s.cfg.Store.Snapshot()
	data.HostManager = s.hostManagerEnabled()
	if data.HostManager {
		data.Hosts = s.assignableHostOptions(r, snapshot)
	}
	s.buildDevices(snapshot)
	base := s.newBase(w, r, title, subtitle, "deployments")
	base.BackURL = "/setup/" + data.Type.Path
	base.DevicesCount = s.visibleDeploymentCount(r)
	data.baseData = base
	s.render(w, "deployment_form", data)
}

func (s *Server) deploymentTarget(r *http.Request) (deploymentType, string, bool) {
	typ, ok := s.deploymentType(r.PathValue("kind"))
	if !ok {
		return deploymentType{}, "", false
	}
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = r.PostFormValue("mode")
	}
	switch mode {
	case "quick", "manual", "import":
		return typ, mode, true
	}
	return deploymentType{}, "", false
}

func (s *Server) deploymentCounts(projects []store.ProjectView) map[string]int {
	types := s.integrationTypes()
	known := make(map[string]bool, len(types))
	for _, t := range types {
		if t.Kind != "" {
			known[t.Kind] = true
		}
	}
	counts := make(map[string]int, len(types))
	for _, p := range projects {
		if isHostProject(p) {
			continue
		}
		kind := projectKind(p)
		if !s.kindLoaded(kind) {
			continue
		}
		if known[kind] {
			counts[kind]++
		} else {
			counts["other"]++
		}
	}
	return counts
}

// redirectToDeployments keeps old /projects links working while the UI uses
// /deployments. The admin API stays under /api/v1/admin/projects.
func redirectToDeployments(w http.ResponseWriter, r *http.Request) {
	target := "/deployments"
	path := strings.TrimPrefix(r.URL.Path, "/projects")
	switch {
	case path == "/new", path == "/new/", path == "/new/create", path == "/new/import":
		target = "/deployments/new"
	case path == "/new/quick":
		target = "/setup/diy-port?mode=quick"
	case path != "":
		target += path
	}
	if r.URL.RawQuery != "" {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusMovedPermanently)
}
