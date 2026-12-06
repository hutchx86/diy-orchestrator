package web

import (
	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

// buildInference asks the integration for its own inference panel.
func (s *Server) buildInference(project store.ProjectView) *integrations.Inference {
	if provider, ok := s.integrations.InferenceFor(projectKind(project)); ok {
		return provider.Inference(project)
	}
	return nil
}

// buildPanels asks a manifest-backed integration for generic tables.
func (s *Server) buildPanels(project store.ProjectView, kind string) []integrations.Panel {
	if provider, ok := s.integrations.PanelsFor(kind); ok {
		return provider.Panels(project)
	}
	return nil
}
