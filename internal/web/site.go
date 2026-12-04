package web

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type siteView struct {
	ID             string
	Name           string
	Role           string
	Health         string
	HealthLabel    string
	HealthClass    string
	Sync           string
	Peers          string
	RX             string
	TX             string
	Handshake      string
	Subnets        string
	DisabledPeers  []string
	RoutesKnown    bool
	RoutesDisabled bool
	CertStatus     string
	CertChanged    bool
	Exposure       string
	ConsoleCertURL string
	Endpoint       string
	Kind           string
	Fritz          bool
}

func siteViews(project store.ProjectView) []siteView {
	if project.Report == nil {
		return nil
	}
	out := make([]siteView, 0)
	for _, entity := range project.Report.Entities {
		if entity.Kind != "site" {
			continue
		}
		v := siteView{
			ID:          entity.ID,
			Name:        entity.Name,
			Health:      entity.Health,
			HealthLabel: healthLabel(entity.Health),
			HealthClass: healthClass(entity.Health),
		}
		if v.Name == "" {
			v.Name = entity.ID
		}
		for _, st := range entity.States {
			switch st.Key {
			case "role":
				v.Role = fmt.Sprint(st.Value)
			case "sync":
				v.Sync = fmt.Sprint(st.Value)
			case "lan_subnets":
				v.Subnets = fmt.Sprint(st.Value)
			case "disabled_peers":
				v.RoutesKnown = true
				for _, id := range strings.Split(fmt.Sprint(st.Value), ",") {
					if id = strings.TrimSpace(id); id != "" {
						v.DisabledPeers = append(v.DisabledPeers, id)
					}
				}
			case "cert_status":
				v.CertStatus = fmt.Sprint(st.Value)
				v.CertChanged = strings.EqualFold(v.CertStatus, "changed") || strings.EqualFold(v.CertStatus, "mismatch")
			case "exposure":
				v.Exposure = fmt.Sprint(st.Value)
			case "console_cert_url":
				v.ConsoleCertURL = fmt.Sprint(st.Value)
			case "endpoint":
				v.Endpoint = fmt.Sprint(st.Value)
			case "type":
				v.Kind = fmt.Sprint(st.Value)
				v.Fritz = strings.EqualFold(v.Kind, "fritzbox")
			}
		}
		v.RoutesDisabled = len(v.DisabledPeers) > 0
		for _, m := range entity.Metrics {
			switch m.Key {
			case "peers_up":
				v.Peers = formatMetric(m)
			case "rx.bytes_per_second":
				v.RX = formatMetric(m)
			case "tx.bytes_per_second":
				v.TX = formatMetric(m)
			case "last_handshake":
				v.Handshake = formatMetric(m)
			}
		}
		out = append(out, v)
	}
	return out
}

func findSite(project store.ProjectView, id string) (siteView, bool) {
	for _, v := range siteViews(project) {
		if v.ID == id {
			return v, true
		}
	}
	return siteView{}, false
}

func siteScoped(a control.Action) bool {
	for _, f := range a.Fields {
		if f.Name == "site_id" {
			return true
		}
	}
	return false
}

func capabilitySet(project store.ProjectView) map[string]bool {
	set := make(map[string]bool)
	for _, c := range capabilities(project) {
		set[c] = true
	}
	return set
}

func (s *Server) siteActions(project store.ProjectView) []actionView {
	allowed := capabilitySet(project)
	out := make([]actionView, 0)
	for _, a := range control.Actions(projectKind(project)) {
		if a.Name == "routes.set_enabled" || a.Name == "site.sync" {
			continue
		}
		if !siteScoped(a) || !allowed[a.Name] {
			continue
		}
		out = append(out, s.buildActionView(project, a))
	}
	sort.SliceStable(out, func(i, j int) bool {
		return !out[i].Destructive && out[j].Destructive
	})
	return out
}

type sitePage struct {
	baseData
	Project     store.ProjectView
	Site        siteView
	Actions     []actionView
	Commands    []commandView
	Routes      []routeView
	AnyDisabled bool
	RoutesKnown bool
	Notice      string
	CanSync     bool
	CanPinCert  bool
}

func (s *Server) handleSite(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	site, ok := findSite(project, r.PathValue("siteID"))
	if !ok {
		http.NotFound(w, r)
		return
	}

	snapshot := s.cfg.Store.Snapshot()
	_, _, _, alerts := s.buildDevices(snapshot)
	base := s.newBase(w, r, "Site control", project.Name, "deployments")
	base.BackURL = "/deployments/" + project.ID
	base.DevicesCount = len(snapshot)
	base.AlertCount = alerts

	commands := make([]commandView, 0)
	for _, c := range s.cfg.Control.List(project.ID, 50) {
		if fmt.Sprint(c.Params["site_id"]) != site.ID {
			continue
		}
		commands = append(commands, commandView{
			ID:          c.ID,
			Action:      c.Action,
			Status:      string(c.Status),
			StatusClass: commandStatusClass(c.Status),
			Created:     c.CreatedAt.Format("2006-01-02 15:04:05"),
			Completed:   formatOptionalTime(c.CompletedAt),
			Error:       c.Error,
			Params:      jsonText(c.Params),
			Result:      jsonText(c.Result),
			CanCancel:   c.Status == control.StatusPending,
		})
	}

	routes := siteRoutes(project, site)
	anyDisabled := false
	for _, rt := range routes {
		if rt.Disabled {
			anyDisabled = true
			break
		}
	}
	notice := ""
	if q := r.URL.Query().Get("queued"); q != "" {
		notice = "Command queued: " + q
	}
	caps := capabilitySet(project)

	s.render(w, "site", sitePage{
		baseData:    base,
		Project:     project,
		Site:        site,
		Actions:     s.siteActions(project),
		Commands:    commands,
		Routes:      routes,
		AnyDisabled: anyDisabled,
		RoutesKnown: site.RoutesKnown,
		Notice:      notice,
		CanSync:     caps["site.sync"] && !site.Fritz,
		CanPinCert:  caps["cert.pin"] && !site.Fritz,
	})
}

func applySitePreselect(av actionView, site siteView) actionView {
	av.SiteID = site.ID
	av.SiteName = site.Name
	fields := av.Fields[:0]
	for _, f := range av.Fields {
		if f.Name == "site_id" {
			continue
		}
		if f.Name == "peer_id" {
			opts := f.Options[:0]
			for _, o := range f.Options {
				if o.Value != site.ID {
					opts = append(opts, o)
				}
			}
			f.Options = opts
		}
		fields = append(fields, f)
	}
	av.Fields = fields
	return av
}

type routeView struct {
	PeerID   string
	PeerName string
	Subnets  string
	Disabled bool
}

func siteRoutes(project store.ProjectView, site siteView) []routeView {
	disabled := make(map[string]bool, len(site.DisabledPeers))
	for _, id := range site.DisabledPeers {
		disabled[id] = true
	}
	out := make([]routeView, 0)
	for _, peer := range siteViews(project) {
		if peer.ID == site.ID {
			continue
		}
		out = append(out, routeView{
			PeerID:   peer.ID,
			PeerName: peer.Name,
			Subnets:  peer.Subnets,
			Disabled: disabled[peer.ID],
		})
	}
	return out
}

func (s *Server) handleSiteRoutes(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	siteID := r.PathValue("siteID")
	if _, ok := findSite(project, siteID); !ok {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/deployments/"+project.ID+"/sites/"+siteID, http.StatusSeeOther)
}
