package web

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/enroll"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type hostView struct {
	ID          string
	Name        string
	Hostname    string
	OS          string
	Kernel      string
	Arch        string
	Agent       string
	Address     string
	CPU         string
	Memory      string
	Disk        string
	Temperature string
	Load1       string
	Load5       string
	Load15      string
	LastReport  string
	Health      string
	HealthClass string
	Deployments int
}

type hostsData struct {
	baseData
	Hosts []hostView
}

type hostPage struct {
	baseData
	Host        hostView
	Deployments []store.ProjectView
	Commands    []commandView
	Usage       []usageView
	CanUpdate   bool
	CanDeploy   bool
	CanUndeploy bool
	Notice      string
	Error       string
}

type newHostData struct {
	baseData
	Error string
}

type hostRenameData struct {
	baseData
	Host  hostView
	Name  string
	Error string
}

type hostDeployData struct {
	baseData
	Host     hostView
	Kinds    []string
	Error    string
	Kind     string
	Name     string
	Console  string
	Instance string
	Parent   string
	Accel    string
}

func isHostProject(p store.ProjectView) bool { return p.Kind == "diy-host" }

func integrationProjects(projects []store.ProjectView) []store.ProjectView {
	out := make([]store.ProjectView, 0, len(projects))
	for _, p := range projects {
		if !isHostProject(p) {
			out = append(out, p)
		}
	}
	return out
}

func hostProjects(projects []store.ProjectView) []store.ProjectView {
	out := make([]store.ProjectView, 0)
	for _, p := range projects {
		if isHostProject(p) {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func hostOptions(projects []store.ProjectView) []hostOption {
	hosts := hostProjects(projects)
	out := make([]hostOption, 0, len(hosts))
	for _, p := range hosts {
		out = append(out, hostOption{ID: p.ID, Name: p.Name, Deploy: hasCapability(p, "host.deploy")})
	}
	return out
}

func hasCapability(p store.ProjectView, name string) bool {
	for _, c := range capabilities(p) {
		if c == name {
			return true
		}
	}
	return false
}

func hostViewFor(p store.ProjectView, now time.Time, deployments int) hostView {
	v := hostView{ID: p.ID, Name: p.Name, Hostname: p.Name, Health: "unknown", HealthClass: "warn", Deployments: deployments}
	if p.Report == nil {
		v.LastReport = "never"
		return v
	}
	d := p.Report
	if d.Instance.Name != "" {
		v.Hostname = d.Instance.Name
	}
	v.Address = d.Instance.Address
	states := make(map[string]string)
	for _, s := range d.States {
		states[s.Key] = fmt.Sprint(s.Value)
	}
	v.OS = states["os.distribution"]
	v.Kernel = states["kernel"]
	v.Arch = states["arch"]
	v.Agent = states["agent.version"]
	metrics := make(map[string]string)
	for _, m := range d.Metrics {
		metrics[m.Key] = formatMetric(m)
	}
	v.CPU = metrics["cpu.percent"]
	v.Temperature = metrics["temp.celsius"]
	v.Load1 = metrics["load.1"]
	v.Load5 = metrics["load.5"]
	v.Load15 = metrics["load.15"]
	memUsed, memTotal := metrics["mem.used.bytes"], metrics["mem.total.bytes"]
	if memUsed != "" && memTotal != "" {
		v.Memory = memUsed + " / " + memTotal
	} else {
		v.Memory = memUsed
	}
	diskUsed, diskTotal := metrics["disk.used.bytes"], metrics["disk.total.bytes"]
	if diskUsed != "" && diskTotal != "" {
		v.Disk = diskUsed + " / " + diskTotal
	} else {
		v.Disk = diskUsed
	}
	if p.LastReportAt != nil {
		age := now.Sub(*p.LastReportAt)
		if age < 0 {
			age = 0
		}
		v.LastReport = shortDuration(age) + " ago"
	}
	v.Health = d.Instance.Health
	v.HealthClass = healthClass(v.Health)
	return v
}

func (s *Server) handleHosts(w http.ResponseWriter, r *http.Request) {
	snapshot := s.cfg.Store.Snapshot()
	projects := hostProjects(snapshot)
	now := s.now()
	hosts := make([]hostView, 0, len(projects))
	for _, p := range projects {
		count := 0
		for _, other := range snapshot {
			if other.HostID == p.ID {
				count++
			}
		}
		hosts = append(hosts, hostViewFor(p, now, count))
	}
	base := s.newBase(w, r, "Hosts", "Machines running the diy host agent.", "hosts")
	base.DevicesCount = len(integrationProjects(snapshot))
	s.render(w, "hosts", hostsData{baseData: base, Hosts: hosts})
}

func (s *Server) handleHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	snapshot := s.cfg.Store.Snapshot()
	deployments := make([]store.ProjectView, 0)
	for _, p := range snapshot {
		if p.HostID == r.PathValue("id") {
			deployments = append(deployments, p)
		}
	}
	base := s.newBase(w, r, "Host", p.Name, "hosts")
	base.BackURL = "/hosts"
	base.DevicesCount = len(integrationProjects(snapshot))
	notice := ""
	switch r.URL.Query().Get("queued") {
	case "host.update":
		notice = "Host update queued. The agent will download, verify and restart with the new binary."
	case "host.deploy":
		notice = "Deployment queued. The host agent will install it on its next poll."
	case "host.undeploy":
		notice = "Uninstall queued. The host agent will stop and remove the deployment on its next poll."
	}
	s.render(w, "host", hostPage{
		baseData:    base,
		Host:        hostViewFor(p, s.now(), len(deployments)),
		Deployments: deployments,
		Commands:    s.commandViews(p.ID, 10),
		Usage:       s.buildUsage(p),
		CanUpdate:   hasCapability(p, "host.update"),
		CanDeploy:   hasCapability(p, "host.deploy"),
		CanUndeploy: hasCapability(p, "host.undeploy"),
		Notice:      notice,
		Error:       r.URL.Query().Get("error"),
	})
}

func (s *Server) handleUpdateHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	if !hasCapability(p, "host.update") {
		http.Error(w, "this host has not advertised host.update", http.StatusConflict)
		return
	}
	if _, err := s.cfg.Control.Submit(p.ID, "diy-host", "host.update", nil, true, requestActor(r)); err != nil {
		http.Error(w, controlFormError(err), http.StatusBadRequest)
		return
	}
	s.cfg.Store.Audit("host_update_queued", map[string]any{"project_id": p.ID, "actor": requestActor(r)})
	http.Redirect(w, r, "/hosts/"+p.ID+"?queued=host.update", http.StatusSeeOther)
}

func (s *Server) handleHostRenameForm(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	base := s.newBase(w, r, "Rename host", p.Name, "hosts")
	base.BackURL = "/hosts/" + p.ID
	s.render(w, "host_rename", hostRenameData{baseData: base, Host: hostViewFor(p, s.now(), 0), Name: p.Name})
}

func (s *Server) handleRenameHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if err := s.cfg.Store.RenameProject(p.ID, name); err != nil {
		base := s.newBase(w, r, "Rename host", p.Name, "hosts")
		base.BackURL = "/hosts/" + p.ID
		s.render(w, "host_rename", hostRenameData{
			baseData: base, Host: hostViewFor(p, s.now(), 0), Name: name, Error: formError(err),
		})
		return
	}
	s.cfg.Store.Audit("host_renamed", map[string]any{
		"project_id": p.ID, "old_name": p.Name, "new_name": name, "actor": requestActor(r),
	})
	http.Redirect(w, r, "/hosts/"+p.ID, http.StatusSeeOther)
}

func (s *Server) handleDeleteHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	if r.PostFormValue("confirm_text") != "Delete" {
		http.Redirect(w, r, "/hosts/"+p.ID+"?error="+url.QueryEscape("Type Delete before removing this host."), http.StatusSeeOther)
		return
	}
	deployments := 0
	for _, other := range s.cfg.Store.Snapshot() {
		if other.HostID == p.ID {
			deployments++
		}
	}
	if deployments > 0 {
		http.Redirect(w, r, "/hosts/"+p.ID+"?error="+url.QueryEscape(
			"Remove or reassign every deployment on this host before deleting it."), http.StatusSeeOther)
		return
	}
	if err := s.cfg.Store.DeleteProject(p.ID); err != nil {
		http.Redirect(w, r, "/hosts/"+p.ID+"?error="+url.QueryEscape(formError(err)), http.StatusSeeOther)
		return
	}
	s.cfg.Control.DeleteProject(p.ID)
	s.cfg.Store.Audit("host_deleted", map[string]any{
		"project_id": p.ID, "name": p.Name, "actor": requestActor(r),
	})
	http.Redirect(w, r, "/hosts", http.StatusSeeOther)
}

func (s *Server) handleRetryHostDeploy(w http.ResponseWriter, r *http.Request) {
	host, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(host) {
		http.NotFound(w, r)
		return
	}
	if !hasCapability(host, "host.deploy") {
		http.Error(w, "this host has not advertised host.deploy", http.StatusConflict)
		return
	}
	project, ok := s.cfg.Store.Get(r.PathValue("projectID"))
	if !ok || project.HostID != host.ID || project.HostInstall == nil {
		http.NotFound(w, r)
		return
	}
	if !hostDeployKind(project.HostInstall.Kind) {
		http.Error(w, "this deployment's integration has no host installer", http.StatusConflict)
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		http.Error(w, "confirmation is required", http.StatusBadRequest)
		return
	}
	install := *project.HostInstall
	install.QueuedAt = s.now().UTC()
	if err := s.cfg.Store.SetHostInstall(project.ID, &install); err != nil {
		http.Error(w, "could not update the install settings", http.StatusInternalServerError)
		return
	}
	reportKey, err := s.retryKey(project, apikey.ScopeReport, "retry-report")
	if err != nil {
		http.Error(w, "could not issue a report key for the retry", http.StatusInternalServerError)
		return
	}
	controlKey, err := s.retryKey(project, apikey.ScopeControl, "retry-control")
	if err != nil {
		http.Error(w, "could not issue a control key for the retry", http.StatusInternalServerError)
		return
	}
	if err := s.queueHostInstall(host, project, &install, reportKey, controlKey, true, requestActor(r)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.cfg.Store.Audit("host_deploy_retried", map[string]any{
		"project_id": project.ID, "host_id": host.ID, "actor": requestActor(r),
	})
	http.Redirect(w, r, "/hosts/"+host.ID+"?queued=host.deploy", http.StatusSeeOther)
}

func (s *Server) handleUndeployHost(w http.ResponseWriter, r *http.Request) {
	host, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(host) {
		http.NotFound(w, r)
		return
	}
	if !hasCapability(host, "host.undeploy") {
		http.Error(w, "this host has not advertised host.undeploy", http.StatusConflict)
		return
	}
	deployment, ok := s.cfg.Store.Get(r.PathValue("projectID"))
	if !ok || deployment.HostID != host.ID {
		http.NotFound(w, r)
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		http.Error(w, "confirmation is required", http.StatusBadRequest)
		return
	}
	if _, err := s.cfg.Control.Submit(host.ID, "diy-host", "host.undeploy",
		map[string]any{"project_id": deployment.ID}, true, requestActor(r)); err != nil {
		http.Error(w, controlFormError(err), http.StatusBadRequest)
		return
	}
	s.cfg.Store.Audit("host_undeploy_queued", map[string]any{
		"project_id": deployment.ID, "host_id": host.ID, "actor": requestActor(r),
	})
	http.Redirect(w, r, "/hosts/"+host.ID+"?queued=host.undeploy", http.StatusSeeOther)
}

func (s *Server) handleHostDeployForm(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	if !hasCapability(p, "host.deploy") {
		http.Error(w, "this host has not advertised host.deploy", http.StatusConflict)
		return
	}
	kind := ""
	if len(control.HostDeployKinds) > 0 {
		kind = control.HostDeployKinds[0]
	}
	s.renderHostDeployPage(w, r, p, hostDeployData{
		Host:     hostViewFor(p, s.now(), 0),
		Kinds:    control.HostDeployKinds,
		Kind:     kind,
		Instance: "main",
		Accel:    "auto",
	})
}

func (s *Server) handleHostDeploy(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	if !hasCapability(p, "host.deploy") {
		http.Error(w, "this host has not advertised host.deploy", http.StatusConflict)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	data := hostDeployData{
		Host:     hostViewFor(p, s.now(), 0),
		Kinds:    control.HostDeployKinds,
		Kind:     strings.TrimSpace(r.PostFormValue("kind")),
		Name:     strings.TrimSpace(r.PostFormValue("name")),
		Console:  strings.TrimSpace(r.PostFormValue("console")),
		Instance: strings.TrimSpace(r.PostFormValue("instance_name")),
		Parent:   strings.TrimSpace(r.PostFormValue("parent_iface")),
		Accel:    r.PostFormValue("accel"),
	}
	if data.Instance == "" {
		data.Instance = "main"
	}
	if data.Accel == "" {
		data.Accel = "auto"
	}
	if r.PostFormValue("confirm") != "yes" {
		data.Error = "Confirm that the host agent may install and start the deployment."
		s.renderHostDeployPage(w, r, p, data)
		return
	}
	if !hostDeployKind(data.Kind) {
		data.Error = "This host agent cannot install that integration yet."
		s.renderHostDeployPage(w, r, p, data)
		return
	}
	if err := validateQuickForm(data.Console, data.Instance, data.Parent, data.Accel); err != nil {
		data.Error = err.Error()
		s.renderHostDeployPage(w, r, p, data)
		return
	}

	if _, err := s.queueHostDeploy(p, data, requestActor(r)); err != nil {
		data.Error = err.Error()
		s.renderHostDeployPage(w, r, p, data)
		return
	}
	http.Redirect(w, r, "/hosts/"+p.ID+"?queued=host.deploy", http.StatusSeeOther)
}

func (s *Server) queueHostDeploy(host store.ProjectView, data hostDeployData, actor string) (store.ProjectView, error) {
	for _, p := range s.cfg.Store.Snapshot() {
		if p.HostID == host.ID && p.HostInstall != nil &&
			p.HostInstall.Kind == data.Kind && p.HostInstall.Instance == data.Instance {
			return store.ProjectView{}, fmt.Errorf("instance %q is already assigned to this host", data.Instance)
		}
	}
	project, reportKey, err := s.cfg.Store.CreateProject(data.Name, data.Kind, 0)
	if err != nil {
		return store.ProjectView{}, fmt.Errorf("%s", formError(err))
	}
	cleanup := func() {
		s.cfg.Control.DeleteProject(project.ID)
		if err := s.cfg.Store.DeleteProject(project.ID); err != nil {
			log.Printf("web: clean up host deploy project %s: %v", project.ID, err)
		}
	}
	_, controlKey, err := s.cfg.Store.AddKey(project.ID, "control", []string{apikey.ScopeControl}, 0)
	if err != nil {
		cleanup()
		return store.ProjectView{}, fmt.Errorf("the deployment was created, but its control key could not be issued")
	}
	if err := s.cfg.Store.SetHost(project.ID, host.ID); err != nil {
		cleanup()
		return store.ProjectView{}, fmt.Errorf("the deployment was created, but it could not be assigned to this host")
	}
	install := &store.HostInstall{
		Kind: data.Kind, Console: data.Console, Instance: data.Instance,
		Parent: data.Parent, Accel: data.Accel, QueuedAt: s.now().UTC(),
	}
	if err := s.cfg.Store.SetHostInstall(project.ID, install); err != nil {
		cleanup()
		return store.ProjectView{}, fmt.Errorf("the deployment was created, but its install settings could not be saved")
	}
	if err := s.queueHostInstall(host, project, install, reportKey, controlKey, false, actor); err != nil {
		cleanup()
		return store.ProjectView{}, err
	}
	return project, nil
}

func (s *Server) retryKey(project store.ProjectView, scope, name string) (string, error) {
	for _, key := range project.Keys {
		if key.RevokedAt != nil {
			continue
		}
		hasScope := false
		for _, candidate := range key.Scopes {
			if candidate == scope {
				hasScope = true
				break
			}
		}
		if !hasScope {
			continue
		}
		_, token, err := s.cfg.Store.RotateKey(project.ID, key.ID, 0)
		return token, err
	}
	_, token, err := s.cfg.Store.AddKey(project.ID, name, []string{scope}, 0)
	return token, err
}

func (s *Server) queueHostInstall(host store.ProjectView, project store.ProjectView, install *store.HostInstall, reportKey, controlKey string, force bool, actor string) error {
	token, err := s.cfg.Enroll.Issue(enroll.Record{
		ProjectID:      project.ID,
		ProjectName:    project.Name,
		Kind:           project.Kind,
		ReportKey:      reportKey,
		ControlKey:     controlKey,
		ReportInterval: defaultReportInterval,
	})
	if err != nil {
		return fmt.Errorf("the deployment was created, but its install token could not be issued")
	}
	params := map[string]any{
		"project_id":    project.ID,
		"project_name":  project.Name,
		"kind":          install.Kind,
		"token":         token,
		"console":       install.Console,
		"instance_name": install.Instance,
		"parent_iface":  install.Parent,
		"accel":         install.Accel,
		"force":         force,
	}
	if _, err := s.cfg.Control.Submit(host.ID, "diy-host", "host.deploy", params, true, actor); err != nil {
		s.cfg.Enroll.Revoke(token)
		return fmt.Errorf("%s", controlFormError(err))
	}
	s.cfg.Store.Audit("host_deploy_queued", map[string]any{
		"project_id": project.ID, "host_id": host.ID, "kind": install.Kind, "actor": actor,
	})
	return nil
}

func (s *Server) renderHostDeployPage(w http.ResponseWriter, r *http.Request, p store.ProjectView, data hostDeployData) {
	snapshot := s.cfg.Store.Snapshot()
	base := s.newBase(w, r, "Add deployment", "Install an integration on "+p.Name, "hosts")
	base.BackURL = "/hosts/" + p.ID
	base.DevicesCount = len(integrationProjects(snapshot))
	data.baseData = base
	s.render(w, "host_deploy", data)
}

func hostDeployKind(kind string) bool {
	for _, k := range control.HostDeployKinds {
		if k == kind {
			return true
		}
	}
	return false
}

func (s *Server) handleNewHostForm(w http.ResponseWriter, r *http.Request) {
	base := s.newBase(w, r, "Add host", "Install a host agent on a machine.", "hosts")
	base.BackURL = "/hosts"
	s.render(w, "new_host", newHostData{baseData: base})
}

func (s *Server) handleCreateHost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	project, reportKey, err := s.cfg.Store.CreateProject(name, "diy-host", 0)
	if err != nil {
		base := s.newBase(w, r, "Add host", "Install a host agent on a machine.", "hosts")
		s.render(w, "new_host", newHostData{baseData: base, Error: formError(err)})
		return
	}
	_, controlKey, err := s.cfg.Store.AddKey(project.ID, "control", []string{apikey.ScopeControl}, 0)
	if err != nil {
		s.render(w, "deployments", s.deploymentsData(w, r, s.cfg.Store.Snapshot(),
			"The host was created, but its control key could not be issued."))
		return
	}
	token, err := s.cfg.Enroll.Issue(enroll.Record{
		ProjectID:      project.ID,
		ProjectName:    project.Name,
		Kind:           "diy-host",
		ReportKey:      reportKey,
		ControlKey:     controlKey,
		ReportInterval: defaultReportInterval,
	})
	if err != nil {
		s.render(w, "deployments", s.deploymentsData(w, r, s.cfg.Store.Snapshot(),
			"The host was created, but its enrollment token could not be issued."))
		return
	}
	s.cfg.Store.Audit("host_created", map[string]any{"project_id": project.ID, "name": project.Name})
	s.cfg.Store.Audit("enroll_issued", map[string]any{"project_id": project.ID, "remote": remoteHost(r)})
	base := s.baseURL(r)
	s.finishKey(w, r, oneTimeItem{
		Action:       "Host install ready",
		ProjectName:  project.Name,
		Kind:         "diy-host",
		Endpoint:     s.reportEndpoint(r),
		Mode:         "host",
		Command:      hostInstallCommand(base, token),
		TokenExpires: s.cfg.Enroll.ExpiresAt(s.now()),
	})
}

func hostInstallCommand(base, token string) string {
	return "curl -fsSL " + shellQuote(base+"/install/diy-host.sh") +
		" | sudo sh -s -- --orchestrator " + shellQuote(base) +
		" --token " + shellQuote(token)
}
