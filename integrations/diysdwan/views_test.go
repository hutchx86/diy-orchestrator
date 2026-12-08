package diysdwan

import (
	"reflect"
	"testing"

	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestSitesParsesReportedStates(t *testing.T) {
	project := store.ProjectView{Report: &info.DeviceInfo{Entities: []info.Entity{
		{ID: "hub", Kind: "site", Health: "ok", States: []info.State{
			{Key: "role", Value: "Hub"},
			{Key: "lan_subnets", Value: "10.1.0.0/24, ,10.2.0.0/24"}, // leak-allow: test address
			{Key: "disabled_peers", Value: "b, c"},
			{Key: "cert_status", Value: "Mismatch"},
			{Key: "type", Value: "FritzBox"},
			{Key: "exposure_json", Value: "{not json"},
		}},
		{ID: "ignored", Kind: "peer"},
	}}}
	sites := Integration{}.Sites(project)
	if len(sites) != 1 {
		t.Fatalf("sites = %d, want 1 (non-site entities skipped)", len(sites))
	}
	s := sites[0]
	if s.Name != "hub" {
		t.Errorf("name fallback = %q, want entity ID", s.Name)
	}
	if !s.Hub || !s.Fritz || !s.CertChanged || !s.RoutesKnown || !s.RoutesDisabled {
		t.Errorf("flags hub=%v fritz=%v cert=%v known=%v disabled=%v", s.Hub, s.Fritz, s.CertChanged, s.RoutesKnown, s.RoutesDisabled)
	}
	if want := []string{"10.1.0.0/24", "10.2.0.0/24"}; !reflect.DeepEqual(s.SubnetsList, want) { // leak-allow: test address
		t.Errorf("subnets = %v, want %v", s.SubnetsList, want)
	}
	if want := []string{"b", "c"}; !reflect.DeepEqual(s.DisabledPeers, want) {
		t.Errorf("disabled peers = %v, want %v", s.DisabledPeers, want)
	}
	if s.ExposurePolicy != nil {
		t.Errorf("malformed exposure_json produced a policy: %+v", s.ExposurePolicy)
	}
}

func TestSitesWithoutReport(t *testing.T) {
	if sites := (Integration{}).Sites(store.ProjectView{}); sites != nil {
		t.Fatalf("sites = %+v, want nil", sites)
	}
}
