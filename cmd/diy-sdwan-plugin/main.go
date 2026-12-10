// Command diy-sdwan-plugin is the out-of-process view provider for diy-sdwan.
package main

import (
	"log"
	"os"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/integrations/diysdwan"
	"github.com/hutchx86/diy-orchestrator/integrations/plugin"
)

type handler struct{}

func (handler) Providers() []string {
	return []string{integrations.CapabilityEntityMeta, integrations.CapabilitySites}
}

func (handler) EntityMeta(project plugin.Project) (string, int) {
	return diysdwan.Integration{}.EntityMeta(project.View())
}

func (handler) Sites(project plugin.Project) []integrations.Site {
	return diysdwan.Integration{}.Sites(project.View())
}

func (handler) Exposure(project plugin.Project, site integrations.Site) integrations.ExposureView {
	return diysdwan.Integration{}.ExposureEditor(project.View(), site)
}

func (handler) Routes(project plugin.Project, site integrations.Site) []integrations.RouteView {
	return diysdwan.Integration{}.Routes(project.View(), site)
}

func main() {
	if err := plugin.Serve(handler{}, os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
