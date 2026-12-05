// Package builtin assembles the integrations that ship with the orchestrator.
package builtin

import (
	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/integrations/diyhost"
	"github.com/hutchx86/diy-orchestrator/integrations/diykey"
	"github.com/hutchx86/diy-orchestrator/integrations/diyphone"
	"github.com/hutchx86/diy-orchestrator/integrations/diyport"
	"github.com/hutchx86/diy-orchestrator/integrations/diysdwan"
	"github.com/hutchx86/diy-orchestrator/integrations/diyswitch"
)

// New returns the built-in integration registry.
func New() (*integrations.Registry, error) {
	return integrations.New(
		diyhost.New(),
		diyport.New(),
		diykey.New(),
		diyswitch.New(),
		diysdwan.New(),
		diyphone.New(),
	)
}

// MustNew is for callers whose built-in set is compile-time constant. It
// panics only if the static catalog itself is inconsistent.
func MustNew() *integrations.Registry {
	registry, err := New()
	if err != nil {
		panic("integrations: " + err.Error())
	}
	return registry
}
