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
