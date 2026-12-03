package web

import (
	"fmt"
	"net/http"
	"sort"

	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type siteView struct {
	ID          string
	Name        string
	Role        string
	Health      string
	HealthLabel string
	HealthClass string
	Sync        string
	Peers       string
	RX          string
	TX          string
	Handshake   string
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
			}
		}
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

func (s *Server) siteActions(project store.ProjectView) []actionView {
	caps := capabilities(project)
	allowed := make(map[string]bool, len(caps))
	for _, c := range caps {
		allowed[c] = true
	}
	out := make([]actionView, 0)
	for _, a := range control.Actions(projectKind(project)) {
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
	Project  store.ProjectView
	Site     siteView
	Actions  []actionView
	Commands []commandView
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
	base := s.newBase(w, r, "Site control", project.Name, "projects")
	base.BackURL = "/projects/" + project.ID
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

	s.render(w, "site", sitePage{
		baseData: base,
		Project:  project,
		Site:     site,
		Actions:  s.siteActions(project),
		Commands: commands,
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
