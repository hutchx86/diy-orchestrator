// Command diy-plugin-demo is a reference out-of-process integration. It is
// built and copied into an integration directory next to its manifest; the
// orchestrator server does not link it.
package main

import (
	"log"
	"os"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/integrations/plugin"
)

type handler struct{}

func (handler) Providers() []string {
	return []string{integrations.CapabilityEntityMeta}
}

func (handler) EntityMeta(project plugin.Project) (string, int) {
	label := "Widgets"
	count := 0
	if project.Report != nil {
		count = len(project.Report.Entities)
	}
	return label, count
}

func main() {
	if err := plugin.Serve(handler{}, os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
