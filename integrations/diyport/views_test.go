package diyport

import (
	"testing"

	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestCamerasToleratesShortEntityID(t *testing.T) {
	project := store.ProjectView{Report: &info.DeviceInfo{Entities: []info.Entity{
		{ID: "cam", Kind: "camera", Name: "cam", Health: "ok"},
	}}}
	cameras := Integration{}.Cameras(project)
	if len(cameras) != 1 || cameras[0].Name != "cam" {
		t.Fatalf("cameras = %+v", cameras)
	}
}
