package integrations

import "testing"

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		current  string
		required string
		want     bool
	}{
		{"1.2.3", "1.2.3", true},
		{"1.2.3", "1.2.0", true},
		{"1.2.3", "1.3", false},
		{"2", "1.9.9", true},
		{"v1.2.3", "1.2", true},
		{"1.2", "1.2.0", true},
		{"1.2", "1.2.1", false},
		{"dev", "99.0.0", true},
		{"1.2.3", "", true},
	}
	for _, tc := range cases {
		if got := VersionAtLeast(tc.current, tc.required); got != tc.want {
			t.Errorf("VersionAtLeast(%q, %q) = %v, want %v", tc.current, tc.required, got, tc.want)
		}
	}
	if VersionAtLeast("1.2.3", "not-a-version") {
		t.Error("an invalid required version was accepted")
	}
	if !ValidVersion("1.2.3") || !ValidVersion("1") {
		t.Error("a valid dotted version was rejected")
	}
	for _, bad := range []string{"", "1.", ".1", "1.2-beta", "v", "1..2"} {
		if ValidVersion(bad) {
			t.Errorf("ValidVersion(%q) = true", bad)
		}
	}
}

type dependencyIntegration struct {
	fake
	deps []string
	min  string
}

func (d dependencyIntegration) Dependencies() []string { return d.deps }
func (d dependencyIntegration) MinVersion() string     { return d.min }

func TestDependencyProblem(t *testing.T) {
	base := fake{meta: Metadata{Kind: "a", Path: "a", Name: "A", Class: "k-a"}}

	if got := DependencyProblem(base, "1.0.0"); got != "" {
		t.Fatalf("plain integration reported %q", got)
	}

	ok := dependencyIntegration{fake: base, deps: []string{"sh"}, min: "1.0.0"}
	if got := DependencyProblem(ok, "1.2.0"); got != "" {
		t.Fatalf("satisfied dependencies reported %q", got)
	}

	missing := dependencyIntegration{fake: base, deps: []string{"definitely-not-a-command-xyz"}}
	if got := DependencyProblem(missing, "1.0.0"); got == "" {
		t.Fatal("a missing command was not reported")
	}

	old := dependencyIntegration{fake: base, min: "2.0.0"}
	got := DependencyProblem(old, "1.0.0")
	if got == "" {
		t.Fatal("an old orchestrator was not reported")
	}
	if !contains(got, "requires orchestrator 2.0.0") {
		t.Fatalf("reason = %q", got)
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
