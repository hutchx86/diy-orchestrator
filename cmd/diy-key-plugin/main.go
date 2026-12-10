// Command diy-key-plugin is the out-of-process view provider for diy-key.
package main

import (
	"log"
	"os"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/integrations/diykey"
	"github.com/hutchx86/diy-orchestrator/integrations/plugin"
)

type handler struct{}

func (handler) Providers() []string {
	return []string{integrations.CapabilityEntityMeta, integrations.CapabilityInference}
}

func (handler) EntityMeta(project plugin.Project) (string, int) {
	return diykey.Integration{}.EntityMeta(project.View())
}

func (handler) Inference(project plugin.Project) *integrations.Inference {
	return diykey.Integration{}.Inference(project.View())
}

func main() {
	if err := plugin.Serve(handler{}, os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
