package builtin

import (
	"reflect"
	"testing"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/integrations/spec"
	"github.com/hutchx86/diy-orchestrator/internal/control"
)

// The shipped manifests are the production catalog during the migration. They
// must match the Go built-ins until the Go packages are removed.
func TestShippedManifestsMatchBuiltins(t *testing.T) {
	items, errs := spec.LoadDir("../../integrations/manifests")
	if len(errs) > 0 {
		t.Fatalf("manifest errors: %v", errs)
	}
	if len(items) != len(Items()) {
		t.Fatalf("manifests = %d, builtins = %d", len(items), len(Items()))
	}
	byKind := make(map[string]integrations.Integration, len(items))
	for _, item := range items {
		byKind[item.Metadata().Kind] = item
	}
	for _, want := range Items() {
		meta := want.Metadata()
		got, ok := byKind[meta.Kind]
		if !ok {
			t.Errorf("%s has no shipped manifest", meta.Kind)
			continue
		}
		if got.Metadata() != meta {
			t.Errorf("%s metadata:\n got %+v\nwant %+v", meta.Kind, got.Metadata(), meta)
		}
		if !sameActions(got.Actions(), want.Actions()) {
			t.Errorf("%s actions differ", meta.Kind)
		}
		if !reflect.DeepEqual(got.Install(), want.Install()) {
			t.Errorf("%s install differs", meta.Kind)
		}
		if got.PrimaryMetric() != want.PrimaryMetric() {
			t.Errorf("%s primary metric = %q, want %q", meta.Kind, got.PrimaryMetric(), want.PrimaryMetric())
		}
		if !reflect.DeepEqual(got.NavNodes(), want.NavNodes()) {
			t.Errorf("%s nav nodes = %v, want %v", meta.Kind, got.NavNodes(), want.NavNodes())
		}
		for _, action := range want.Actions() {
			if got.GroupSummary(action.Group) != want.GroupSummary(action.Group) {
				t.Errorf("%s group summary %q = %q, want %q", meta.Kind, action.Group,
					got.GroupSummary(action.Group), want.GroupSummary(action.Group))
			}
		}
	}
}

func sameActions(got, want []control.Action) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !sameAction(got[i], want[i]) {
			return false
		}
	}
	return true
}

func sameAction(got, want control.Action) bool {
	if got.Name != want.Name || got.Label != want.Label || got.Group != want.Group ||
		got.Description != want.Description || got.Destructive != want.Destructive ||
		got.Interruptive != want.Interruptive || got.LongRunning != want.LongRunning {
		return false
	}
	if !reflect.DeepEqual(got.SecretResults, want.SecretResults) {
		return false
	}
	if len(got.Fields) != len(want.Fields) {
		return false
	}
	for i := range got.Fields {
		if !reflect.DeepEqual(got.Fields[i], want.Fields[i]) {
			return false
		}
	}
	return true
}
