// Command diy-port-plugin is the out-of-process view provider for diy-port.
// The orchestrator starts it only while the integration is enabled.
package main

import (
	"log"
	"os"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/integrations/diyport"
	"github.com/hutchx86/diy-orchestrator/integrations/plugin"
)

type handler struct{}

func (handler) Providers() []string {
	return []string{
		integrations.CapabilityEntityMeta,
		integrations.CapabilityCameras,
		integrations.CapabilityInference,
	}
}

func (handler) EntityMeta(project plugin.Project) (string, int) {
	return diyport.Integration{}.EntityMeta(project.View())
}

func (handler) Cameras(project plugin.Project) []integrations.Camera {
	return diyport.Integration{}.Cameras(project.View())
}

func (handler) ApplyCameraNames(cameras []integrations.Camera, names map[string]string) {
	diyport.Integration{}.ApplyCameraNames(cameras, names)
}

func (handler) Inference(project plugin.Project) *integrations.Inference {
	return diyport.Integration{}.Inference(project.View())
}

func main() {
	if err := plugin.Serve(handler{}, os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
