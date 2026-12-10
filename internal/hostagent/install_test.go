package hostagent

import (
	"testing"

	"github.com/hutchx86/diy-orchestrator/integrations/builtin"
)

// withInstall adds the host.deploy install descriptor the orchestrator now
// sends. The test binary may use the compiled catalog; the shipped agent does
// not.
func withInstall(t *testing.T, kind string, params map[string]any) map[string]any {
	t.Helper()
	install, ok := builtin.MustNew().Install(kind)
	if !ok || install.Host.Installer == "" {
		t.Fatalf("%s has no host installer", kind)
	}
	host := map[string]any{
		"installer":       install.Host.Installer,
		"unit_pattern":    install.Host.UnitPattern,
		"source_dir":      install.Host.SourceDir,
		"interface":       install.Host.Interface,
		"single_instance": install.Host.SingleInstance,
		"result":          install.Host.Result,
	}
	params["install"] = map[string]any{
		"console": install.Console.String(),
		"parent":  install.Parent,
		"accel":   install.Accel,
		"host":    host,
	}
	return params
}
