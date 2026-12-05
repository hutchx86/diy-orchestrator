package web

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/hutchx86/diy-orchestrator/internal/modules"
)

// navItem is the template view of a visible node.
type navItem struct {
	Key      string
	Label    string
	Href     string
	On       bool
	Children []navItem
}

// coreNodes are the pages that stay in the core. A module can add sections to
// them, but it cannot remove or rename them.
func coreNodes() []modules.Node {
	return []modules.Node{
		{Key: "fleet", Label: "Overview", Route: "/", Order: 10, Kind: modules.Builtin},
		// Deployments exists only while an integration contributes a
		// deployment type. With no integration there is nothing to deploy.
		{Key: "deployments", Label: "Deployments", Route: "/deployments", Order: 20, Kind: modules.GatedBuiltin},
		// Hosts belongs to the host manager module.
		{Key: "hosts", Label: "Hosts", Route: "/hosts", Order: 30, Kind: modules.GatedBuiltin},
		{Key: "alerts", Label: "Alerts", Route: "/alerts", Order: 40, Kind: modules.Builtin},
		{Key: "activity", Label: "Activity", Route: "/activity", Order: 50, Kind: modules.Builtin},
		{Key: "settings", Label: "Settings", Route: "/settings", Order: 60, Kind: modules.Builtin},
	}
}

// navItems builds the sidebar from the module registry, with the integration
// registry deciding whether a gated builtin has any contributor.
func (s *Server) navItems(active string) []navItem {
	if s.modules == nil {
		return nil
	}
	gate := func(node modules.Node) bool {
		return s.integrations != nil && s.integrations.ReferencesNode(node.Key)
	}
	return navTree(s.modules.NavWithGate(gate), active)
}

func navTree(items []modules.NavItem, active string) []navItem {
	out := make([]navItem, 0, len(items))
	for _, item := range items {
		out = append(out, navItem{
			Key:      item.Key,
			Label:    item.Label,
			Href:     item.Href,
			On:       item.Key == active,
			Children: navTree(item.Children, active),
		})
	}
	return out
}

// reservedRoute keeps a module from shadowing a core route. ServeMux panics on
// a duplicate pattern, and a silent override would hide core pages.
func reservedRoute(route string) bool {
	reserved := []string{
		"/api", "/auth", "/install", "/static", "/healthz",
		"/hosts", "/deployments", "/setup", "/settings", "/device-settings",
		"/alerts", "/activity", "/projects", "/csrf",
	}
	for _, prefix := range reserved {
		if route == prefix || strings.HasPrefix(route, prefix+"/") {
			return true
		}
	}
	return false
}

// addModuleTemplates merges each module's templates into the core set. A name
// collision is an error: the later module must not silently replace core or
// another module's section template.
func addModuleTemplates(dst *template.Template, mods []modules.Module) error {
	for _, mod := range mods {
		if mod.Templates == nil {
			continue
		}
		sub, err := template.New(mod.ID).ParseFS(mod.Templates, "*.html")
		if err != nil {
			return fmt.Errorf("module %s templates: %w", mod.ID, err)
		}
		for _, tmpl := range sub.Templates() {
			if tmpl.Tree == nil || tmpl.Name() == mod.ID {
				continue
			}
			if dst.Lookup(tmpl.Name()) != nil {
				return fmt.Errorf("module %s template %q is already defined", mod.ID, tmpl.Name())
			}
			if _, err := dst.AddParseTree(tmpl.Name(), tmpl.Tree); err != nil {
				return fmt.Errorf("module %s template %q: %w", mod.ID, tmpl.Name(), err)
			}
		}
	}
	return nil
}
