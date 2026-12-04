package web

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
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
	CanUpdate   bool
	Notice      string
}

type newHostData struct {
	baseData
	Error string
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
	canUpdate := false
	for _, c := range capabilities(p) {
		if c == "host.update" {
			canUpdate = true
			break
		}
	}
	notice := ""
	if r.URL.Query().Get("queued") == "host.update" {
		notice = "Host update queued. The agent will download, verify and restart with the new binary."
	}
	s.render(w, "host", hostPage{
		baseData:    base,
		Host:        hostViewFor(p, s.now(), len(deployments)),
		Deployments: deployments,
		CanUpdate:   canUpdate,
		Notice:      notice,
	})
}

func (s *Server) handleUpdateHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok || !isHostProject(p) {
		http.NotFound(w, r)
		return
	}
	found := false
	for _, c := range capabilities(p) {
		if c == "host.update" {
			found = true
			break
		}
	}
	if !found {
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
