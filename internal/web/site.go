package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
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
	ExposurePolicy *exposurePolicy
	SubnetsList    []string
	ConsoleCertURL string
	Endpoint       string
	Kind           string
	Fritz          bool
	Hub            bool
}

type peerExposure struct {
	SiteID     string   `json:"siteId"`
	AllSubnets bool     `json:"allSubnets"`
	Subnets    []string `json:"subnets"`
}

type exposurePolicy struct {
	EgressAll  bool           `json:"egressAll"`
	Egress     []peerExposure `json:"egress"`
	IngressAll bool           `json:"ingressAll"`
	Ingress    []peerExposure `json:"ingress"`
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
				v.Hub = strings.EqualFold(v.Role, "hub")
			case "sync":
				v.Sync = fmt.Sprint(st.Value)
			case "lan_subnets":
				v.Subnets = fmt.Sprint(st.Value)
				for _, subnet := range strings.Split(v.Subnets, ",") {
					if subnet = strings.TrimSpace(subnet); subnet != "" {
						v.SubnetsList = append(v.SubnetsList, subnet)
					}
				}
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
			case "exposure_json":
				var policy exposurePolicy
				if err := json.Unmarshal([]byte(fmt.Sprint(st.Value)), &policy); err == nil {
					v.ExposurePolicy = &policy
				}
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
	Project         store.ProjectView
	Site            siteView
	Actions         []actionView
	Commands        []commandView
	Routes          []routeView
	AnyDisabled     bool
	RoutesKnown     bool
	Notice          string
	Error           string
	CanSync         bool
	CanPinCert      bool
	Exposure        exposureView
	CanEditExposure bool
}

type exposurePeerView struct {
	ID       string
	Name     string
	Subnets  []string
	Selected bool
	Egress   map[string]bool
	Ingress  map[string]bool
}

type exposureView struct {
	Open  bool
	Peers []exposurePeerView
}

func exposureEditor(project store.ProjectView, site siteView) exposureView {
	out := exposureView{
		Open: site.ExposurePolicy == nil ||
			(site.ExposurePolicy.EgressAll && site.ExposurePolicy.IngressAll),
	}
	for _, peer := range siteViews(project) {
		if peer.ID == site.ID || strings.EqualFold(peer.Role, "hub") {
			continue
		}
		v := exposurePeerView{
			ID: peer.ID, Name: peer.Name, Subnets: peer.SubnetsList,
			Egress: map[string]bool{}, Ingress: map[string]bool{},
		}
		if !out.Open {
			for _, e := range site.ExposurePolicy.Egress {
				if e.SiteID != peer.ID {
					continue
				}
				v.Selected = true
				if e.AllSubnets {
					for _, subnet := range peer.SubnetsList {
						v.Egress[subnet] = true
					}
				} else {
					for _, subnet := range e.Subnets {
						v.Egress[subnet] = true
					}
				}
			}
			for _, i := range site.ExposurePolicy.Ingress {
				if i.SiteID != peer.ID {
					continue
				}
				v.Selected = true
				if i.AllSubnets {
					for _, subnet := range site.SubnetsList {
						v.Ingress[subnet] = true
					}
				} else {
					for _, subnet := range i.Subnets {
						v.Ingress[subnet] = true
					}
				}
			}
		}
		out.Peers = append(out.Peers, v)
	}
	return out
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
	if site.Hub {
		http.Redirect(w, r, "/deployments/"+project.ID, http.StatusSeeOther)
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
	errMsg := ""
	if q := r.URL.Query().Get("error"); q != "" {
		errMsg = q
	}
	caps := capabilitySet(project)

	s.render(w, "site", sitePage{
		baseData:        base,
		Project:         project,
		Site:            site,
		Actions:         s.siteActions(project),
		Commands:        commands,
		Routes:          routes,
		AnyDisabled:     anyDisabled,
		RoutesKnown:     site.RoutesKnown,
		Notice:          notice,
		Error:           errMsg,
		CanSync:         caps["site.sync"] && !site.Fritz && !site.Hub,
		CanPinCert:      caps["cert.pin"] && !site.Fritz && !site.Hub,
		Exposure:        exposureEditor(project, site),
		CanEditExposure: caps["site.update"] && !site.Fritz && !site.Hub,
	})
}

func (s *Server) handleExposureForm(w http.ResponseWriter, r *http.Request) {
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
	target := "/deployments/" + project.ID + "/sites/" + site.ID
	if !capabilitySet(project)["site.update"] {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("The agent does not advertise site.update."), http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("Could not read the form."), http.StatusSeeOther)
		return
	}

	policy := exposurePolicy{}
	if r.PostFormValue("all_sites") != "" {
		policy.EgressAll = true
		policy.IngressAll = true
	} else {
		selected := make(map[string]bool)
		for _, id := range r.Form["peer"] {
			selected[id] = true
		}
		for _, peer := range siteViews(project) {
			if peer.ID == site.ID || strings.EqualFold(peer.Role, "hub") || !selected[peer.ID] {
				continue
			}
			policy.Egress = append(policy.Egress, peerExposure{
				SiteID:  peer.ID,
				Subnets: filterSubnets(r.Form["egress_"+peer.ID], peer.SubnetsList),
			})
			policy.Ingress = append(policy.Ingress, peerExposure{
				SiteID:  peer.ID,
				Subnets: filterSubnets(r.Form["ingress_"+peer.ID], site.SubnetsList),
			})
		}
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("Could not build the exposure policy."), http.StatusSeeOther)
		return
	}
	if _, err := s.cfg.Control.Submit(project.ID, "diy-sdwan", "site.update",
		map[string]any{"site_id": site.ID, "exposure_json": string(raw)}, false, requestedBy(r)); err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, target+"?queued=site.update", http.StatusSeeOther)
}

func filterSubnets(want []string, allowed []string) []string {
	ok := make(map[string]bool, len(allowed))
	for _, subnet := range allowed {
		ok[subnet] = true
	}
	out := make([]string, 0, len(want))
	for _, subnet := range want {
		if ok[subnet] {
			out = append(out, subnet)
		}
	}
	return out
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
		if peer.ID == site.ID || peer.Hub || !site.exposureSelects(peer.ID) {
			continue
		}
		allowed := make([]string, 0, len(peer.SubnetsList))
		for _, subnet := range peer.SubnetsList {
			if site.egressAllows(peer.ID, subnet) && peer.ingressAllows(site.ID, subnet) {
				allowed = append(allowed, subnet)
			}
		}
		subnets := "not reported"
		if len(allowed) > 0 {
			subnets = strings.Join(allowed, ", ")
		} else if len(peer.SubnetsList) > 0 {
			continue
		}
		out = append(out, routeView{
			PeerID:   peer.ID,
			PeerName: peer.Name,
			Subnets:  subnets,
			Disabled: disabled[peer.ID],
		})
	}
	return out
}

func (v siteView) exposureSelects(remoteID string) bool {
	if v.ExposurePolicy == nil || (v.ExposurePolicy.EgressAll && v.ExposurePolicy.IngressAll) {
		return true
	}
	egress := v.ExposurePolicy.EgressAll || hasPeerExposure(v.ExposurePolicy.Egress, remoteID)
	ingress := v.ExposurePolicy.IngressAll || hasPeerExposure(v.ExposurePolicy.Ingress, remoteID)
	return egress && ingress
}

func hasPeerExposure(entries []peerExposure, remoteID string) bool {
	for _, entry := range entries {
		if entry.SiteID == remoteID {
			return true
		}
	}
	return false
}

func (v siteView) egressAllows(remoteID, subnet string) bool {
	if v.ExposurePolicy == nil || v.ExposurePolicy.EgressAll {
		return true
	}
	return peerAllowsSubnet(v.ExposurePolicy.Egress, remoteID, subnet)
}

func (v siteView) ingressAllows(remoteID, subnet string) bool {
	if v.ExposurePolicy == nil || v.ExposurePolicy.IngressAll {
		return true
	}
	return peerAllowsSubnet(v.ExposurePolicy.Ingress, remoteID, subnet)
}

func peerAllowsSubnet(entries []peerExposure, remoteID, subnet string) bool {
	for _, entry := range entries {
		if entry.SiteID != remoteID {
			continue
		}
		if entry.AllSubnets {
			return true
		}
		for _, allowed := range entry.Subnets {
			if allowed == subnet {
				return true
			}
		}
	}
	return false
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
