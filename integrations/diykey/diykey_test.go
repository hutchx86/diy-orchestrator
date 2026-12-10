package diykey

import (
	"testing"

	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

func TestEntityMetaCountsWorkItems(t *testing.T) {
	label, n := Integration{}.EntityMeta(store.ProjectView{})
	if label != "Work items" || n != 0 {
		t.Fatalf("no report: %q %d", label, n)
	}
	project := store.ProjectView{Report: &info.DeviceInfo{Entities: []info.Entity{{ID: "a"}, {ID: "b"}}}}
	if _, n := (Integration{}).EntityMeta(project); n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}
}

func TestInferenceWithoutReportIsSafe(t *testing.T) {
	_ = Integration{}.Inference(store.ProjectView{})
}
