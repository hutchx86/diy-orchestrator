package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPepperRefusesToReplaceExistingState(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{"schema":"x","projects":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadPepper(dir); err == nil || !strings.Contains(err.Error(), "no pepper") {
		t.Fatalf("loadPepper = %v, want missing pepper error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pepper")); !os.IsNotExist(err) {
		t.Fatalf("pepper was created despite existing projects: %v", err)
	}
}

func TestLoadPepperCreatesOnEmptyState(t *testing.T) {
	dir := t.TempDir()
	pepper, err := loadPepper(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(pepper) < 32 {
		t.Fatalf("pepper length = %d", len(pepper))
	}
	info, err := os.Stat(filepath.Join(dir, "pepper"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("pepper mode = %o", info.Mode().Perm())
	}
}

func TestLoadPepperUsesEnvironmentOverride(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "projects.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("ab", 32)
	t.Setenv("DIY_ORCHESTRATOR_PEPPER", want)
	pepper, err := loadPepper(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(pepper) != 32 {
		t.Fatalf("pepper length = %d", len(pepper))
	}
}
