package control

import (
	"fmt"
	"strings"
	"testing"
)

type anyAction struct{}

func (anyAction) Actions(string) []Action { return nil }

func (anyAction) FindAction(_, name string) (Action, bool) { return Action{Name: name}, true }

func TestSettingsResultsRedactSecrets(t *testing.T) {
	for _, action := range []string{"settings.get", "settings.set", "settings.restart"} {
		m := New(nil)
		m.SetCatalog(anyAction{})
		cmd, err := m.Submit("p", "kind", action, nil, false, "test")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := m.Next("p"); !ok {
			t.Fatalf("%s was not delivered", action)
		}
		field := map[string]any{"kind": "secret", "secret": true, "value": "hunter2"}
		out, err := m.Result("p", cmd.ID, "succeeded",
			map[string]any{"settings": map[string]any{"system": []any{field}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(out.Result); strings.Contains(got, "hunter2") {
			t.Errorf("%s kept a secret: %s", action, got)
		}
	}
}
