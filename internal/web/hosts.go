package web

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/authn"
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
	Role        string
	RoleClass   string
	Guest       string
	Hypervisor  string
	Deployments int
}

type hostsData struct {
	baseData
	Hosts []hostView
}

type hostDeploymentView struct {
	store.ProjectView
	KindClass   string
	HealthLabel string
	HealthClass string
}

type hostPage struct {
	baseData
	Host              hostView
	Deployments       []hostDeploymentView
	Commands          []commandView
	Usage             []usageView
	CanUpdate         bool
	CanRetry          bool
	CanDeploy         bool
	CanUndeploy       bool
	HiddenDeployments int
	AccessRows        []accessRow
	AccessGroups      []authn.Group
	AccessUsers       []authn.UserView
	Notice            string
	Error             string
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

// hostManagerEnabled reports whether the optional host-management capability
// is loaded. Integrations never depend on it to function; host-based install
// and assignment UI only exist while it is enabled.
func (s *Server) hostManagerEnabled() bool {
	return s.integrations != nil && s.integrations.Enabled("diy-host")
}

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
	v.Role, v.RoleClass = hostRoleView(states["host.role"], states["host.guest"], states["host.hypervisor"])
	v.Guest = virtLabel(states["host.guest"])
	v.Hypervisor = virtLabel(states["host.hypervisor"])
	metrics := make(map[string]string)
	for _, m := range d.Metrics {
		metrics[m.Key] = formatMetric(m)
	}
	v.CPU = metrics["cpu.percent"]
	v.Temperature = metrics["temp.celsius"]
	v.Load1 = metrics["load.1"]
	v.Load5 = metrics["load.5"]
	v.Load15 = metrics["load.15"]
	first := func(keys ...string) string {
		for _, key := range keys {
			if value := metrics[key]; value != "" {
				return value
			}
		}
		return ""
	}
	memUsed := first("mem.used_bytes", "mem.used.bytes")
	memTotal := first("mem.total_bytes", "mem.total.bytes")
	if memUsed != "" && memTotal != "" {
		v.Memory = memUsed + " / " + memTotal
	} else {
		v.Memory = memUsed
	}
	diskUsed := first("disk.used_bytes", "disk.used.bytes")
	diskTotal := first("disk.total_bytes", "disk.total.bytes")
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

func hostRoleView(role, guest, hypervisor string) (string, string) {
	switch role {
	case "vm":
		label := "VM"
		if guest != "" && guest != "unknown" {
			label += " · " + virtLabel(guest)
		}
		return label, "info"
	case "hypervisor":
		label := "Hypervisor"
		if hypervisor != "" {
			label += " · " + virtLabel(hypervisor)
		}
		return label, "accent"
	case "nested":
		label := "Nested hypervisor"
		if hypervisor != "" {
			label += " · " + virtLabel(hypervisor)
		}
		return label, "warn"
	case "baremetal":
		return "Bare metal", "muted"
	default:
		return "", ""
	}
}

func virtLabel(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "":
		return ""
	case "kvm":
		return "KVM"
	case "qemu":
		return "QEMU"
	case "vmware":
		return "VMware"
	case "hyperv":
		return "Hyper-V"
	case "virtualbox":
		return "VirtualBox"
	case "proxmox":
		return "Proxmox"
	case "libvirt":
		return "libvirt"
	case "xen":
		return "Xen"
	case "bochs":
		return "Bochs"
	case "parallels":
		return "Parallels"
	case "gce":
		return "GCE"
	case "ec2":
		return "EC2"
	case "openstack":
		return "OpenStack"
	case "unknown":
		return "Unknown"
	default:
		value := strings.ToLower(strings.TrimSpace(name))
		return strings.ToUpper(value[:1]) + value[1:]
	}
}

func (s *Server) handleHosts(w http.ResponseWriter, r *http.Request) {
	snapshot := s.cfg.Store.Snapshot()
	projects := hostProjects(snapshot)
	now := s.now()
	hosts := make([]hostView, 0, len(projects))
	for _, p := range projects {
		count := 0
		for _, other := range snapshot {
			if other.HostID == p.ID && !s.integrationDisabled(projectKind(other)) {
				count++
			}
		}
		hosts = append(hosts, hostViewFor(p, now, count))
	}
	base := s.newBase(w, r, "Hosts", "Machines running the diy host agent.", "hosts")
	base.DevicesCount = s.visibleDeploymentCount(r)
	s.render(w, "hosts", hostsData{baseData: base, Hosts: hosts})
}

func (s *Server) canDeployToHost(r *http.Request, host store.ProjectView) bool {
	p, ok := s.principal(r)
	if !ok {
		return false
	}
	if p.Admin {
		return true
	}
	_, canDeploy := projectGrant(host, p)
	return canDeploy
}

func (s *Server) assignableHostOptions(r *http.Request, projects []store.ProjectView) []hostOption {
	all := hostOptions(projects)
	out := make([]hostOption, 0, len(all))
	for _, option := range all {
		host, ok := s.cfg.Store.Get(option.ID)
		if ok && s.canDeployToHost(r, host) {
			out = append(out, option)
		}
	}
	return out
}

func (s *Server) projectPath(id string) string {
	if project, ok := s.cfg.Store.Get(id); ok && isHostProject(project) {
		return "/hosts/" + id
	}
	return "/deployments/" + id
}

func (s *Server) handleHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	snapshot := s.cfg.Store.Snapshot()
	deployments := make([]store.ProjectView, 0)
	hidden := 0
	for _, p := range snapshot {
		if p.HostID != r.PathValue("id") {
			continue
		}
		if s.integrationDisabled(projectKind(p)) {
			hidden++
			continue
		}
		deployments = append(deployments, p)
	}
	base := s.newBase(w, r, "Host", p.Name, "hosts")
	base.BackURL = "/hosts"
	base.DevicesCount = s.visibleDeploymentCount(r)
	notice := ""
	switch r.URL.Query().Get("queued") {
	case "host.update":
		notice = "Host update queued. The agent will download, verify and restart with the new binary."
	case "host.deploy":
		notice = "Deployment queued. The host agent will install it on its next poll."
	case "host.undeploy":
		notice = "Uninstall queued. The host agent will stop and remove the deployment on its next poll."
	case "orchestrator.retry":
		notice = "Retry queued. The host agent will report on its next poll instead of waiting out its backoff."
	}
	views := make([]hostDeploymentView, 0, len(deployments))
	for _, d := range deployments {
		v := hostDeploymentView{
			ProjectView: d, KindClass: s.integrations.Class(projectKind(d)),
			HealthLabel: "never reported", HealthClass: "muted",
		}
		if d.Report != nil {
			v.HealthLabel = d.Report.Instance.Health
			v.HealthClass = healthClass(d.Report.Instance.Health)
		}
		views = append(views, v)
	}
	data := hostPage{
		baseData:          base,
		Host:              hostViewFor(p, s.now(), len(deployments)),
		Deployments:       views,
		Commands:          s.commandViews(p.ID, 10),
		Usage:             s.buildUsage(p),
		CanUpdate:         hasCapability(p, "host.update") && s.cfg.HostBinDir != "",
		CanRetry:          hasCapability(p, "orchestrator.retry"),
		CanDeploy:         hasCapability(p, "host.deploy"),
		CanUndeploy:       hasCapability(p, "host.undeploy"),
		HiddenDeployments: hidden,
		AccessRows:        s.accessRows(p),
		Notice:            notice,
		Error:             r.URL.Query().Get("error"),
	}
	if s.cfg.Auth != nil {
		data.AccessGroups = s.cfg.Auth.Groups()
		data.AccessUsers = s.cfg.Auth.Users()
	}
	s.render(w, "host", data)
}

func (s *Server) handleUpdateHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	if s.cfg.HostBinDir == "" {
		http.Error(w, "host assets are not configured on this orchestrator", http.StatusServiceUnavailable)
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

func (s *Server) handleRetryHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	if !hasCapability(p, "orchestrator.retry") {
		http.Error(w, "this host has not advertised orchestrator.retry", http.StatusConflict)
		return
	}
	if _, err := s.cfg.Control.Submit(p.ID, "diy-host", "orchestrator.retry", nil, false, requestActor(r)); err != nil {
		http.Error(w, controlFormError(err), http.StatusBadRequest)
		return
	}
	s.cfg.Store.Audit("host_retry_queued", map[string]any{"project_id": p.ID, "actor": requestActor(r)})
	http.Redirect(w, r, "/hosts/"+p.ID+"?queued=orchestrator.retry", http.StatusSeeOther)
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
	hostInstall, supported := s.integrations.Install(project.HostInstall.Kind)
	if !supported || hostInstall.Host.Installer == "" {
		http.Error(w, "this deployment's integration has no host installer", http.StatusConflict)
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		http.Error(w, "confirmation is required", http.StatusBadRequest)
		return
	}
	install := *project.HostInstall
	install.QueuedAt = s.now().UTC()
	// Issue new keys first. The replaced keys stay active until the host
	// reports a successful install, so a failed or expired retry leaves the
	// running deployment connected.
	oldKeys := make([]string, 0)
	for _, key := range project.Keys {
		if key.RevokedAt == nil {
			oldKeys = append(oldKeys, key.ID)
		}
	}
	reportKey, reportID, err := s.addRetryKey(project.ID, apikey.ScopeReport, "retry-report")
	if err != nil {
		http.Error(w, "could not issue a report key for the retry: "+formError(err), http.StatusConflict)
		return
	}
	controlKey, controlID, err := s.addRetryKey(project.ID, apikey.ScopeControl, "retry-control")
	if err != nil {
		s.dropKeys(project.ID, reportID)
		http.Error(w, "could not issue a control key for the retry: "+formError(err), http.StatusConflict)
		return
	}
	actor := requestActor(r)
	cmdID, err := s.queueHostInstall(host, project, &install, reportKey, controlKey, true, actor)
	if err != nil {
		s.dropKeys(project.ID, reportID, controlID)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.cfg.Store.SetHostInstall(project.ID, &install); err != nil {
		s.dropKeys(project.ID, reportID, controlID)
		http.Error(w, "could not update the install settings", http.StatusInternalServerError)
		return
	}
	s.rememberRetryKeys(cmdID, project.ID, oldKeys, []string{reportID, controlID}, actor)
	s.cfg.Store.Audit("host_deploy_retried", map[string]any{
		"project_id": project.ID, "host_id": host.ID, "actor": actor,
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
	if !ok || deployment.HostID != host.ID || deployment.HostInstall == nil {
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

func hostUndeploySupported(kind string) bool {
	switch kind {
	case "diy-port", "diy-key", "diy-sdwan":
		return true
	}
	return false
}

func (s *Server) hostDeployKinds() []string {
	all := s.integrations.HostDeployKinds()
	out := make([]string, 0, len(all))
	for _, kind := range all {
		if hostUndeploySupported(kind) {
			out = append(out, kind)
		}
	}
	return out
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
	kinds := s.hostDeployKinds()
	kind := ""
	if len(kinds) > 0 {
		kind = kinds[0]
	}
	s.renderHostDeployPage(w, r, p, hostDeployData{
		Host:     hostViewFor(p, s.now(), 0),
		Kinds:    kinds,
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
		Kinds:    s.hostDeployKinds(),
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
	install, supported := s.integrations.Install(data.Kind)
	if !supported || install.Host.Installer == "" {
		data.Error = "This host agent cannot install that integration yet."
		s.renderHostDeployPage(w, r, p, data)
		return
	}
	if install.Console == integrations.ConsoleIgnored {
		data.Console = ""
	}
	if err := validateQuickForm(install, data.Console, data.Instance, data.Parent, data.Accel); err != nil {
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
	if problem := s.integrationProblem(data.Kind); problem != nil {
		return store.ProjectView{}, fmt.Errorf("%s", problem.Message)
	}
	if !hostUndeploySupported(data.Kind) {
		return store.ProjectView{}, fmt.Errorf("host deployment is not supported for %s yet", data.Kind)
	}
	s.hostDeployMu.Lock()
	defer s.hostDeployMu.Unlock()
	for _, p := range s.cfg.Store.Snapshot() {
		if p.HostID != host.ID || p.HostInstall == nil || p.HostInstall.Kind != data.Kind {
			continue
		}
		// Some integrations are a single system service with one env file, so a
		// host can run only one whatever the instance name.
		if install, ok := s.integrations.Install(data.Kind); ok && install.Host.SingleInstance {
			return store.ProjectView{}, fmt.Errorf("this host already runs the %s hub %q", data.Kind, p.Name)
		}
		if p.HostInstall.Instance == data.Instance {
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
	if _, err := s.queueHostInstall(host, project, install, reportKey, controlKey, false, actor); err != nil {
		cleanup()
		return store.ProjectView{}, err
	}
	return project, nil
}

// addRetryKey issues a new key for a retry and returns its token and ID.
func (s *Server) addRetryKey(projectID, scope, name string) (string, string, error) {
	_, token, err := s.cfg.Store.AddKey(projectID, name, []string{scope}, 0)
	if err != nil {
		return "", "", err
	}
	id, _, _ := apikey.Parse(token)
	return token, id, nil
}

// dropKeys removes keys issued for a retry that was not queued.
func (s *Server) dropKeys(projectID string, ids ...string) {
	for _, id := range ids {
		if err := s.cfg.Store.RevokeKey(projectID, id); err != nil {
			log.Printf("web: revoke unused retry key %s: %v", id, err)
			continue
		}
		if err := s.cfg.Store.DeleteKey(projectID, id); err != nil {
			log.Printf("web: delete unused retry key %s: %v", id, err)
		}
	}
}

// rememberRetryKeys keeps the keys that a retry will replace. They are revoked
// only after the host reports a successful install.
func (s *Server) rememberRetryKeys(commandID, projectID string, keyIDs, newKeyIDs []string, actor string) {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	s.retryRevocations[commandID] = retryRevocation{
		ProjectID: projectID, CommandID: commandID,
		KeyIDs:    append([]string(nil), keyIDs...),
		NewKeyIDs: append([]string(nil), newKeyIDs...),
		Actor:     actor,
	}
}

// finishRetryKeys revokes the replaced keys after a successful install, or
// the newly issued keys after a failed attempt.
func (s *Server) finishRetryKeys(commandID string, success bool) {
	s.retryMu.Lock()
	pending, ok := s.retryRevocations[commandID]
	if ok {
		delete(s.retryRevocations, commandID)
	}
	s.retryMu.Unlock()
	if !ok {
		return
	}
	keys, event := pending.KeyIDs, "host_deploy_retry_key_revoked"
	if !success {
		keys, event = pending.NewKeyIDs, "host_deploy_retry_key_discarded"
	}
	s.revokeRetryKeys(pending.ProjectID, keys, pending.Actor, event, !success)
}

func (s *Server) revokeRetryKeys(projectID string, keyIDs []string, actor, event string, remove bool) {
	for _, keyID := range keyIDs {
		if err := s.cfg.Store.RevokeKey(projectID, keyID); err != nil {
			log.Printf("web: revoke retry key %s: %v", keyID, err)
			continue
		}
		if remove {
			if err := s.cfg.Store.DeleteKey(projectID, keyID); err != nil {
				log.Printf("web: delete retry key %s: %v", keyID, err)
			}
		}
		s.cfg.Store.Audit(event, map[string]any{
			"project_id": projectID, "key_id": keyID, "actor": actor,
		})
	}
}

// sweepRetries settles retries whose command expired without a result.
func (s *Server) sweepRetries() {
	s.retryMu.Lock()
	pending := make([]retryRevocation, 0, len(s.retryRevocations))
	for id, entry := range s.retryRevocations {
		pending = append(pending, entry)
		_ = id
	}
	s.retryMu.Unlock()
	for _, entry := range pending {
		cmd, ok := s.cfg.Control.Get(entry.ProjectID, entry.CommandID)
		if ok {
			switch cmd.Status {
			case control.StatusSucceeded:
				s.finishRetryKeys(entry.CommandID, true)
				continue
			case control.StatusFailed, control.StatusExpired, control.StatusCancelled:
				s.finishRetryKeys(entry.CommandID, false)
				continue
			default:
				continue
			}
		}
		s.finishRetryKeys(entry.CommandID, false)
	}
}

func (s *Server) queueHostInstall(host store.ProjectView, project store.ProjectView, install *store.HostInstall, reportKey, controlKey string, force bool, actor string) (string, error) {
	descriptor, err := s.hostInstallDescriptor(install.Kind)
	if err != nil {
		return "", err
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
		return "", fmt.Errorf("the deployment was created, but its install token could not be issued")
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
		"install":       descriptor,
	}
	cmd, err := s.cfg.Control.SubmitInternal(host.ID, "diy-host", "host.deploy", params, true, actor)
	if err != nil {
		s.cfg.Enroll.Revoke(token)
		return "", fmt.Errorf("%s", controlFormError(err))
	}
	s.cfg.Store.Audit("host_deploy_queued", map[string]any{
		"project_id": project.ID, "host_id": host.ID, "kind": install.Kind, "actor": actor,
	})
	return cmd.ID, nil
}

// hostInstallDescriptor is the part of an integration's install surface the
// host agent needs to run the deployment. Sending it with host.deploy lets the
// agent stay free of a compiled integration catalog.
func (s *Server) hostInstallDescriptor(kind string) (map[string]any, error) {
	install, ok := s.integrations.Install(kind)
	if !ok || install.Host.Installer == "" {
		return nil, fmt.Errorf("integration %q has no host installer", kind)
	}
	return map[string]any{
		"console": install.Console.String(),
		"parent":  install.Parent,
		"accel":   install.Accel,
		"host": map[string]any{
			"installer":       install.Host.Installer,
			"unit_pattern":    install.Host.UnitPattern,
			"source_dir":      install.Host.SourceDir,
			"interface":       install.Host.Interface,
			"single_instance": install.Host.SingleInstance,
			"result":          install.Host.Result,
		},
	}, nil
}

func (s *Server) renderHostDeployPage(w http.ResponseWriter, r *http.Request, p store.ProjectView, data hostDeployData) {
	base := s.newBase(w, r, "Add deployment", "Install an integration on "+p.Name, "hosts")
	base.BackURL = "/hosts/" + p.ID
	base.DevicesCount = s.visibleDeploymentCount(r)
	data.baseData = base
	s.render(w, "host_deploy", data)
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
		ProjectID:    project.ID,
		ProjectName:  project.Name,
		Kind:         "diy-host",
		Endpoint:     s.reportEndpoint(r),
		Mode:         "host",
		Command:      hostInstallCommand(base, token, s.cfg.AllowPlaintext),
		TokenExpires: s.cfg.Enroll.ExpiresAt(s.now()),
	})
}

func hostInstallCommand(base, token string, allowPlain bool) string {
	cmd := "umask 077; TOKEN_FILE=$(mktemp); printf '%s' " + shellQuote(token) + " > \"$TOKEN_FILE\"; " +
		"curl -fsSL " + shellQuote(base+"/install/diy-host.sh") +
		" | sudo sh -s -- --orchestrator " + shellQuote(base) +
		" --token-file \"$TOKEN_FILE\""
	if allowPlain && plaintextURL(base) {
		cmd += " --allow-plaintext"
	}
	return cmd + "; rc=$?; rm -f \"$TOKEN_FILE\"; exit $rc"
}
