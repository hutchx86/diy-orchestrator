package integrations

import (
	"os/exec"
	"strconv"
	"strings"
)

// DependencyProvider is implemented by integrations that can only be loaded
// after host commands exist or after a minimum orchestrator version.
type DependencyProvider interface {
	Dependencies() []string
	MinVersion() string
}

// DependencyProblem explains why an integration cannot be enabled, or returns
// an empty string when its dependencies are satisfied. Missing commands are
// resolved through PATH.
func DependencyProblem(item Integration, currentVersion string) string {
	provider, ok := item.(DependencyProvider)
	if !ok {
		return ""
	}
	var missing []string
	for _, command := range provider.Dependencies() {
		command = strings.TrimSpace(command)
		if command == "" {
			continue
		}
		if _, err := exec.LookPath(command); err != nil {
			missing = append(missing, command)
		}
	}
	var reasons []string
	if len(missing) > 0 {
		reasons = append(reasons, "missing on PATH: "+strings.Join(missing, ", "))
	}
	if required := strings.TrimSpace(provider.MinVersion()); required != "" && !VersionAtLeast(currentVersion, required) {
		reasons = append(reasons, "requires orchestrator "+required+", running "+currentVersion)
	}
	if len(reasons) == 0 {
		return ""
	}
	return strings.Join(reasons, "; ") + ". Install the missing dependency or upgrade, then restart diyorchestrator."
}

// VersionAtLeast reports whether current is at least required. Both are dotted
// numeric versions. A current version of "dev" satisfies everything so a
// development build can load any manifest.
func VersionAtLeast(current, required string) bool {
	required = strings.TrimSpace(required)
	if required == "" {
		return true
	}
	want, ok := parseVersion(required)
	if !ok {
		return false
	}
	have, ok := parseVersion(current)
	if !ok {
		return strings.EqualFold(strings.TrimSpace(current), "dev")
	}
	length := len(want)
	if len(have) > length {
		length = len(have)
	}
	for i := 0; i < length; i++ {
		var w, h int
		if i < len(want) {
			w = want[i]
		}
		if i < len(have) {
			h = have[i]
		}
		if h != w {
			return h > w
		}
	}
	return true
}

// ValidVersion reports whether value is a dotted numeric version.
func ValidVersion(value string) bool {
	_, ok := parseVersion(value)
	return ok
}

func parseVersion(value string) ([]int, bool) {
	value = strings.TrimPrefix(strings.TrimSpace(value), "v")
	if value == "" {
		return nil, false
	}
	parts := strings.Split(value, ".")
	out := make([]int, len(parts))
	for i, part := range parts {
		if part == "" {
			return nil, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}
