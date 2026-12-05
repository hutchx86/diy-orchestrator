package diysdwan

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/store"
	"github.com/hutchx86/diy-orchestrator/internal/uiview"
)

// EntityMeta names the site count on the deployment page.
func (Integration) EntityMeta(project store.ProjectView) (string, int) {
	return "Sites", len(Integration{}.Sites(project))
}

// Sites builds the site list from the last report.
func (Integration) Sites(project store.ProjectView) []integrations.Site {
	if project.Report == nil {
		return nil
	}
	out := make([]integrations.Site, 0)
	for _, entity := range project.Report.Entities {
		if entity.Kind != "site" {
			continue
		}
		v := integrations.Site{
			ID:          entity.ID,
			Name:        entity.Name,
			Health:      entity.Health,
			HealthLabel: uiview.HealthLabel(entity.Health),
			HealthClass: uiview.HealthClass(entity.Health),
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
				var policy integrations.ExposurePolicy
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
				v.Peers = uiview.Metric(m)
			case "rx.bytes_per_second":
				v.RX = uiview.Metric(m)
			case "tx.bytes_per_second":
				v.TX = uiview.Metric(m)
			case "last_handshake":
				v.Handshake = uiview.Metric(m)
			}
		}
		out = append(out, v)
	}
	return out
}

// ExposureEditor builds the exposure editor for one site.
func (Integration) ExposureEditor(project store.ProjectView, site integrations.Site) integrations.ExposureView {
	return integrations.ExposureEditor(Integration{}.Sites(project), site)
}

// Routes builds the route override table for one site.
func (Integration) Routes(project store.ProjectView, site integrations.Site) []integrations.RouteView {
	return integrations.Routes(Integration{}.Sites(project), site)
}
