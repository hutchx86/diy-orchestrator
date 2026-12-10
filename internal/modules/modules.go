// Package modules composes the admin UI from a core shell and per-project
// modules. The core owns every page shell and route; a module contributes
// sections into a node. A node is a navigation entry plus the route it points
// at.
package modules

import (
	"fmt"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// Kind says who serves a node's route.
type Kind int

const (
	// Builtin nodes are served by core code and are always visible.
	Builtin Kind = iota
	// GatedBuiltin nodes are served by core code but appear only while at
	// least one enabled module references them.
	GatedBuiltin
	// SectionHost nodes are served by the shared section container. Modules
	// declare these and register sections into them.
	SectionHost
)

func (k Kind) String() string {
	switch k {
	case Builtin:
		return "builtin"
	case GatedBuiltin:
		return "gated-builtin"
	case SectionHost:
		return "section-host"
	}
	return "unknown"
}

// Node is a navigation entry and the route it points at.
type Node struct {
	Key    string
	Parent string
	Label  string
	Icon   string
	Order  int
	Route  string
	Kind   Kind
	// ModuleID is filled by New. It is empty for core nodes.
	ModuleID string
}

// Section is a piece of a node's page supplied by one module.
type Section struct {
	NodeKey  string
	Key      string
	Label    string
	Order    int
	Template string
	// Data returns the template's data. It is called per request so a section
	// can reflect current state. A nil function renders with nil data.
	Data func(*http.Request) (any, error)
	// ModuleID is filled by New.
	ModuleID string
}

// Module is one installable integration.
type Module struct {
	ID         string
	Version    string
	Templates  fs.FS
	Nodes      []Node
	Sections   []Section
	References []string
}

// NavItem is a visible node in render order.
type NavItem struct {
	Key      string
	Label    string
	Href     string
	Icon     string
	Order    int
	Children []NavItem
}

// Registry holds the merged module set. Structural validation happens in New;
// enable and disable only change visibility and never the structure.
type Registry struct {
	mu         sync.RWMutex
	nodes      map[string]Node
	order      []string
	sections   map[string][]Section
	references map[string][]string
	modules    map[string]Module
	moduleIDs  []string
	enabled    map[string]bool
	routes     map[string]string
}

// New validates and merges the core nodes and the installed modules. Every
// module starts enabled; call SetEnabled to change that at runtime.
func New(core []Node, mods []Module) (*Registry, error) {
	r := &Registry{
		nodes:      make(map[string]Node),
		sections:   make(map[string][]Section),
		references: make(map[string][]string),
		modules:    make(map[string]Module),
		enabled:    make(map[string]bool),
		routes:     make(map[string]string),
	}

	for _, node := range core {
		node.ModuleID = ""
		if node.Route == "" {
			node.Route = "/" + node.Key
		}
		if err := r.addNode(node); err != nil {
			return nil, fmt.Errorf("core node %q: %w", node.Key, err)
		}
	}

	for _, module := range mods {
		if !validKey(module.ID) {
			return nil, fmt.Errorf("module id %q must match [a-z][a-z0-9-]*", module.ID)
		}
		if module.Version == "" {
			return nil, fmt.Errorf("module %q has no version", module.ID)
		}
		if _, ok := r.modules[module.ID]; ok {
			return nil, fmt.Errorf("module %q is registered twice", module.ID)
		}
		for _, node := range module.Nodes {
			node.ModuleID = module.ID
			if node.Kind != SectionHost {
				return nil, fmt.Errorf("module %q node %q must be section-host", module.ID, node.Key)
			}
			if node.Route == "" {
				node.Route = "/" + node.Key
			}
			if err := r.addNode(node); err != nil {
				return nil, fmt.Errorf("module %q node %q: %w", module.ID, node.Key, err)
			}
		}
		r.modules[module.ID] = module
		r.moduleIDs = append(r.moduleIDs, module.ID)
		r.enabled[module.ID] = true
	}

	for _, module := range mods {
		seen := make(map[string]bool)
		for _, section := range module.Sections {
			section.ModuleID = module.ID
			if err := validateSection(section); err != nil {
				return nil, fmt.Errorf("module %q section %q: %w", module.ID, section.Key, err)
			}
			scope := section.NodeKey + "\x00" + section.Key
			if seen[scope] {
				return nil, fmt.Errorf("module %q defines section %q twice on node %q", module.ID, section.Key, section.NodeKey)
			}
			seen[scope] = true
			node, ok := r.nodes[section.NodeKey]
			if !ok {
				return nil, fmt.Errorf("module %q section %q names unknown node %q", module.ID, section.Key, section.NodeKey)
			}
			if node.Kind != SectionHost {
				return nil, fmt.Errorf("module %q section %q targets builtin node %q, which does not render module sections", module.ID, section.Key, section.NodeKey)
			}
			r.sections[section.NodeKey] = append(r.sections[section.NodeKey], section)
		}
		for _, ref := range module.References {
			if _, ok := r.nodes[ref]; !ok {
				return nil, fmt.Errorf("module %q references unknown node %q", module.ID, ref)
			}
			r.references[ref] = append(r.references[ref], module.ID)
		}
	}

	for key := range r.nodes {
		r.order = append(r.order, key)
	}
	sort.Slice(r.order, func(i, j int) bool {
		a, b := r.nodes[r.order[i]], r.nodes[r.order[j]]
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Key < b.Key
	})
	for key := range r.sections {
		sort.Slice(r.sections[key], func(i, j int) bool {
			a, b := r.sections[key][i], r.sections[key][j]
			if a.Order != b.Order {
				return a.Order < b.Order
			}
			if a.ModuleID != b.ModuleID {
				return a.ModuleID < b.ModuleID
			}
			return a.Key < b.Key
		})
	}
	if err := r.validateParents(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Registry) addNode(node Node) error {
	if err := validateNode(node); err != nil {
		return err
	}
	existing, ok := r.nodes[node.Key]
	if !ok {
		if owner, taken := r.routes[node.Route]; taken {
			return fmt.Errorf("route %q already belongs to node %q", node.Route, owner)
		}
		r.routes[node.Route] = node.Key
		r.nodes[node.Key] = node
		return nil
	}
	if existing.Route != node.Route {
		return fmt.Errorf("route %q conflicts with %q", node.Route, existing.Route)
	}
	if existing.Parent != node.Parent {
		return fmt.Errorf("parent %q conflicts with %q", node.Parent, existing.Parent)
	}
	if existing.Kind != node.Kind {
		return fmt.Errorf("kind %s conflicts with %s", node.Kind, existing.Kind)
	}
	// Core metadata always wins. Among modules, the lower order then module id
	// wins so the same enabled set always renders the same label.
	if existing.ModuleID == "" {
		return nil
	}
	if node.ModuleID == "" ||
		node.Order < existing.Order ||
		(node.Order == existing.Order && node.ModuleID < existing.ModuleID) {
		r.nodes[node.Key] = node
	}
	return nil
}

func validateNode(node Node) error {
	if !validKey(node.Key) {
		return fmt.Errorf("key must match [a-z][a-z0-9-]*")
	}
	if node.Parent != "" && !validKey(node.Parent) {
		return fmt.Errorf("parent must match [a-z][a-z0-9-]*")
	}
	if node.Label == "" {
		return fmt.Errorf("label is required")
	}
	if node.Kind != Builtin && node.Kind != GatedBuiltin && node.Kind != SectionHost {
		return fmt.Errorf("unknown kind %d", node.Kind)
	}
	if !validRoute(node.Route) {
		return fmt.Errorf("invalid route %q", node.Route)
	}
	if node.Parent == node.Key {
		return fmt.Errorf("node cannot be its own parent")
	}
	return nil
}

func validateSection(section Section) error {
	if !validKey(section.Key) {
		return fmt.Errorf("key must match [a-z][a-z0-9-]*")
	}
	if section.Label == "" {
		return fmt.Errorf("label is required")
	}
	if section.Template == "" {
		return fmt.Errorf("template is required")
	}
	return nil
}

func (r *Registry) validateParents() error {
	for key, node := range r.nodes {
		if node.Parent == "" {
			continue
		}
		if _, ok := r.nodes[node.Parent]; !ok {
			return fmt.Errorf("node %q parent %q is unknown", key, node.Parent)
		}
		seen := map[string]bool{key: true}
		for current := node.Parent; current != ""; {
			if seen[current] {
				return fmt.Errorf("node %q is in a parent cycle", key)
			}
			seen[current] = true
			parent, ok := r.nodes[current]
			if !ok {
				break
			}
			current = parent.Parent
		}
	}
	return nil
}

func validKey(value string) bool {
	if value == "" {
		return false
	}
	for i, c := range value {
		switch {
		case c >= 'a' && c <= 'z':
		case i > 0 && c >= '0' && c <= '9':
		case i > 0 && c == '-':
		default:
			return false
		}
	}
	return true
}

func validRoute(route string) bool {
	if route == "/" {
		return true
	}
	if len(route) < 2 || route[0] != '/' {
		return false
	}
	if strings.ContainsAny(route, " \t\r\n?#") || strings.Contains(route, "//") || strings.Contains(route, "..") {
		return false
	}
	return true
}

// Nav returns the visible node tree in deterministic order. Gated builtins are
// hidden because no external gate was supplied.
func (r *Registry) Nav() []NavItem {
	return r.NavWithGate(nil)
}

// NavWithGate builds the tree with an external gate for gated builtin nodes.
// The web layer supplies the integration registry here.
func (r *Registry) NavWithGate(gate func(Node) bool) []NavItem {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var top []string
	for _, key := range r.order {
		if r.nodes[key].Parent == "" && r.visibleLocked(key, gate) {
			top = append(top, key)
		}
	}
	return r.buildNav(top, gate)
}

func (r *Registry) buildNav(keys []string, gate func(Node) bool) []NavItem {
	items := make([]NavItem, 0, len(keys))
	for _, key := range keys {
		node := r.nodes[key]
		var children []string
		for _, candidate := range r.order {
			if r.nodes[candidate].Parent == key && r.visibleLocked(candidate, gate) {
				children = append(children, candidate)
			}
		}
		items = append(items, NavItem{
			Key:      node.Key,
			Label:    node.Label,
			Href:     node.Route,
			Icon:     node.Icon,
			Order:    node.Order,
			Children: r.buildNav(children, gate),
		})
	}
	return items
}

// Visible reports whether a node currently has a reason to appear. Gated
// builtins need VisibleWithGate.
func (r *Registry) Visible(key string) bool {
	return r.VisibleWithGate(key, nil)
}

// VisibleWithGate reports whether a node appears under the supplied gate.
func (r *Registry) VisibleWithGate(key string, gate func(Node) bool) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.visibleLocked(key, gate)
}

func (r *Registry) visibleLocked(key string, gate func(Node) bool) bool {
	node, ok := r.nodes[key]
	if !ok {
		return false
	}
	switch node.Kind {
	case Builtin:
		return true
	case GatedBuiltin:
		return gate != nil && gate(node)
	}
	for _, section := range r.sections[key] {
		if r.enabled[section.ModuleID] {
			return true
		}
	}
	for _, id := range r.references[key] {
		if r.enabled[id] {
			return true
		}
	}
	return false
}

// Sections returns the enabled sections for a node in deterministic order.
func (r *Registry) Sections(key string) []Section {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Section, 0, len(r.sections[key]))
	for _, section := range r.sections[key] {
		if r.enabled[section.ModuleID] {
			out = append(out, section)
		}
	}
	return out
}

// AllNodes returns every node, visible or not. The route table uses it so a
// module that is enabled later does not need a restart to gain a handler.
func (r *Registry) AllNodes() []Node {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Node, 0, len(r.order))
	for _, key := range r.order {
		out = append(out, r.nodes[key])
	}
	return out
}

// ByRoute returns the node that owns a path.
func (r *Registry) ByRoute(route string) (Node, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	key, ok := r.routes[route]
	if !ok {
		return Node{}, false
	}
	node, ok := r.nodes[key]
	return node, ok
}

// Modules returns the installed modules so the web layer can parse their
// templates.
func (r *Registry) Modules() []Module {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Module, 0, len(r.moduleIDs))
	for _, id := range r.moduleIDs {
		out = append(out, r.modules[id])
	}
	return out
}

// SetEnabled turns a module on or off without changing the validated
// structure.
func (r *Registry) SetEnabled(id string, enabled bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.modules[id]; !ok {
		return fmt.Errorf("unknown module %q", id)
	}
	r.enabled[id] = enabled
	return nil
}

// Enabled reports whether a module is enabled.
func (r *Registry) Enabled(id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.enabled[id]
}
