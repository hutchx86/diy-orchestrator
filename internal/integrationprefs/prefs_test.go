package integrationprefs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingFile(t *testing.T) {
	disabled, exists, err := Load(filepath.Join(t.TempDir(), "integrations.json"))
	if err != nil {
		t.Fatal(err)
	}
	if exists || len(disabled) != 0 {
		t.Fatalf("exists=%v disabled=%v", exists, disabled)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "integrations.json")
	if err := Save(path, []string{"diy-port", "diy-host", "diy-port", " "}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
	disabled, exists, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("file was not reported as existing")
	}
	if len(disabled) != 2 || disabled[0] != "diy-host" || disabled[1] != "diy-port" {
		t.Fatalf("disabled = %v", disabled)
	}
}

func TestLoadRejectsMalformedFile(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"not-json":      `{`,
		"wrong-schema":  `{"schema":"other","disabled":[]}`,
		"unknown-field": `{"schema":"` + Schema + `","disabled":[],"extra":true}`,
	}
	for name, body := range cases {
		path := filepath.Join(dir, name+".json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(path); err == nil {
			t.Errorf("%s: malformed file was accepted", name)
		}
	}
}
