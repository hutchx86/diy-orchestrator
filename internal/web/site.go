package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type siteView = integrations.Site
type peerExposure = integrations.PeerExposure
type exposurePolicy = integrations.ExposurePolicy
type exposurePeerView = integrations.ExposurePeerView
type exposureView = integrations.ExposureView
type routeView = integrations.RouteView

func (s *Server) siteViews(project store.ProjectView) []siteView {
	provider, ok := s.integrations.Sites(projectKind(project))
	if !ok {
		return nil
	}
	return provider.Sites(project)
}

func (s *Server) findSite(project store.ProjectView, id string) (siteView, bool) {
	return integrations.FindSite(s.siteViews(project), id)
}

func (s *Server) exposureEditor(project store.ProjectView, site siteView) exposureView {
	provider, ok := s.integrations.Sites(projectKind(project))
	if !ok {
		return exposureView{}
	}
	return provider.ExposureEditor(project, site)
}

func (s *Server) siteRoutes(project store.ProjectView, site siteView) []routeView {
	provider, ok := s.integrations.Sites(projectKind(project))
	if !ok {
		return nil
	}
	return provider.Routes(project, site)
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
	for _, a := range s.integrations.Actions(projectKind(project)) {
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
	CanEdit         bool
	CanSync         bool
	CanPinCert      bool
	Exposure        exposureView
	CanEditExposure bool
}

func (s *Server) handleSite(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	site, ok := s.findSite(project, r.PathValue("siteID"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if site.Hub {
		http.Redirect(w, r, "/deployments/"+project.ID, http.StatusSeeOther)
		return
	}

	snapshot := s.cfg.Store.Snapshot()
	s.buildDevices(snapshot)
	principal, _ := s.principal(r)
	level, _ := projectGrant(project, principal)
	canEdit := accessRank(level) >= accessRank(store.AccessEdit)
	base := s.newBase(w, r, "Site control", project.Name, "deployments")
	base.BackURL = "/deployments/" + project.ID
	base.DevicesCount = s.visibleDeploymentCount(r)

	commands := make([]commandView, 0)
	for _, c := range s.cfg.Control.List(project.ID, 50) {
		if fmt.Sprint(c.Params["site_id"]) != site.ID {
			continue
		}
		commands = append(commands, commandView{
			ID:              c.ID,
			Action:          c.Action,
			Status:          string(c.Status),
			StatusClass:     commandStatusClass(c.Status),
			Created:         c.CreatedAt.Format("2006-01-02 15:04:05"),
			Completed:       formatOptionalTime(c.CompletedAt),
			Error:           c.Error,
			Params:          jsonText(c.Params),
			Result:          jsonText(c.Result),
			CanCancel:       c.Status == control.StatusPending,
			HasSecretResult: c.HasSecretResult,
			ResultRevealed:  c.ResultRevealed,
		})
	}

	routes := s.siteRoutes(project, site)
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
		CanEdit:         canEdit,
		CanSync:         canEdit && caps["site.sync"] && !site.Fritz && !site.Hub,
		CanPinCert:      canEdit && caps["cert.pin"] && !site.Fritz && !site.Hub,
		Exposure:        s.exposureEditor(project, site),
		CanEditExposure: canEdit && caps["site.update"] && !site.Fritz && !site.Hub,
	})
}

func (s *Server) handleExposureForm(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	site, ok := s.findSite(project, r.PathValue("siteID"))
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
		for _, peer := range s.siteViews(project) {
			if peer.ID == site.ID || strings.EqualFold(peer.Role, "hub") || !selected[peer.ID] {
				continue
			}
			policy.Egress = append(policy.Egress, peerExposure{
				SiteID:  peer.ID,
				Subnets: integrations.FilterSubnets(r.Form["egress_"+peer.ID], peer.SubnetsList),
			})
			policy.Ingress = append(policy.Ingress, peerExposure{
				SiteID:  peer.ID,
				Subnets: integrations.FilterSubnets(r.Form["ingress_"+peer.ID], site.SubnetsList),
			})
		}
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape("Could not build the exposure policy."), http.StatusSeeOther)
		return
	}
	if _, err := s.cfg.Control.Submit(project.ID, projectKind(project), "site.update",
		map[string]any{"site_id": site.ID, "exposure_json": string(raw)}, false, requestedBy(r)); err != nil {
		http.Redirect(w, r, target+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, target+"?queued=site.update", http.StatusSeeOther)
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

func (s *Server) handleSiteRoutes(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	siteID := r.PathValue("siteID")
	if _, ok := s.findSite(project, siteID); !ok {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/deployments/"+project.ID+"/sites/"+siteID, http.StatusSeeOther)
}
