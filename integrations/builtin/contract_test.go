package builtin

import (
	"bytes"
	"testing"
)

// Every built-in integration must satisfy the same basic contract, so a new
// or edited adapter cannot ship an unnamed kind, a duplicate action or a
// broken installer.
func TestBuiltinIntegrationContract(t *testing.T) {
	kinds := map[string]bool{}
	for _, item := range Items() {
		meta := item.Metadata()
		if meta.Kind == "" || meta.Path == "" || meta.Name == "" {
			t.Errorf("integration with empty kind, path or name: %+v", meta)
			continue
		}
		if kinds[meta.Kind] {
			t.Errorf("%s: duplicate kind", meta.Kind)
		}
		kinds[meta.Kind] = true

		names := map[string]bool{}
		for _, action := range item.Actions() {
			if action.Name == "" || action.Label == "" || action.Group == "" {
				t.Errorf("%s: action missing name, label or group: %+v", meta.Kind, action)
			}
			if names[action.Name] {
				t.Errorf("%s: duplicate action %q", meta.Kind, action.Name)
			}
			names[action.Name] = true
			for _, field := range action.Fields {
				if field.Name == "" {
					t.Errorf("%s/%s: field with empty name", meta.Kind, action.Name)
				}
			}
		}

		install := item.Install()
		if len(install.Script) == 0 {
			continue
		}
		if install.ScriptName == "" {
			t.Errorf("%s: installer script without a name", meta.Kind)
		}
		if !bytes.HasPrefix(install.Script, []byte("#!")) {
			t.Errorf("%s: installer does not start with a shebang", meta.Kind)
		}
		// The plaintext rule: private addresses pass, anything else needs
		// an explicit --allow-plaintext.
		if !bytes.Contains(install.Script, []byte("--allow-plaintext")) {
			t.Errorf("%s: installer has no explicit plaintext opt-in", meta.Kind)
		}
	}
	if len(kinds) == 0 {
		t.Fatal("no built-in integrations")
	}
}
