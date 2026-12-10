// Package spec loads an integration from a manifest and its install script.
// The manifest is the drop-in contract: the orchestrator does not need any Go
// code for that integration.
package spec

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hutchx86/diy-orchestrator/integrations"
	"github.com/hutchx86/diy-orchestrator/integrations/plugin"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
	"github.com/hutchx86/diy-orchestrator/internal/uiview"
)

// Schema is the manifest contract version.
const Schema = "diy.orchestrator.integration/v1"

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Manifest is one drop-in integration definition.
type Manifest struct {
	Schema         string            `json:"schema"`
	ID             string            `json:"id"`
	Kind           string            `json:"kind"`
	Category       string            `json:"category"`
	Path           string            `json:"path"`
	Name           string            `json:"name"`
	Mark           string            `json:"mark"`
	Class          string            `json:"class"`
	Summary        string            `json:"summary"`
	Requirements   string            `json:"requirements"`
	Dependencies   []string          `json:"dependencies"`
	MinVersion     string            `json:"min_version"`
	GuideURL       string            `json:"guide_url"`
	Order          int               `json:"order"`
	GroupOrder     int               `json:"group_order"`
	Hidden         bool              `json:"hidden"`
	Quick          bool              `json:"quick"`
	NavNodes       []string          `json:"nav_nodes"`
	GroupSummaries map[string]string `json:"group_summaries"`
	PrimaryMetric  string            `json:"primary_metric"`
	Install        *InstallSpec      `json:"install"`
	Actions        []ActionSpec      `json:"actions"`
	Entity         *EntitySpec       `json:"entity"`
	Panels         []PanelSpec       `json:"panels"`
	Plugin         *PluginSpec       `json:"plugin"`
}

// PluginSpec runs custom view code as a separate process. The manifest still
// carries the static metadata and install data, so a disabled plugin can be
// listed without starting it.
type PluginSpec struct {
	Command   string   `json:"command"`
	Args      []string `json:"args"`
	Providers []string `json:"providers"`
}

// InstallSpec points at a script next to the manifest.
type InstallSpec struct {
	Script         string            `json:"script"`
	ScriptName     string            `json:"script_name"`
	Console        string            `json:"console"`
	Parent         bool              `json:"parent"`
	Accel          bool              `json:"accel"`
	Quick          bool              `json:"quick"`
	HostInstaller  string            `json:"host_installer"`
	UnitPattern    string            `json:"unit_pattern"`
	SourceDir      string            `json:"source_dir"`
	Interface      string            `json:"interface"`
	SingleInstance bool              `json:"single_instance"`
	Result         map[string]string `json:"result"`
}

// ActionSpec is one control action in the manifest.
type ActionSpec struct {
	Name          string      `json:"name"`
	Group         string      `json:"group"`
	Label         string      `json:"label"`
	Description   string      `json:"description"`
	Destructive   bool        `json:"destructive"`
	Interruptive  bool        `json:"interruptive"`
	LongRunning   bool        `json:"long_running"`
	SecretResults []string    `json:"secret_results"`
	Fields        []FieldSpec `json:"fields"`
}

// FieldSpec is one action field.
type FieldSpec struct {
	Name          string   `json:"name"`
	Label         string   `json:"label"`
	Type          string   `json:"type"`
	Required      bool     `json:"required"`
	Options       []string `json:"options"`
	OptionsFrom   string   `json:"options_from"`
	ConfirmSource string   `json:"confirm_source"`
	Help          string   `json:"help"`
}

// EntitySpec names the entities an integration owns.
type EntitySpec struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// PanelSpec is a generic table rendered by the core.
type PanelSpec struct {
	Title      string       `json:"title"`
	Sub        string       `json:"sub"`
	Empty      string       `json:"empty"`
	EntityKind string       `json:"entity_kind"`
	Columns    []ColumnSpec `json:"columns"`
}

// ColumnSpec binds one table column to an entity field, state or metric.
type ColumnSpec struct {
	Label  string `json:"label"`
	Source string `json:"source"`
}

// Integration is a manifest-backed integration.
type Integration struct {
	manifest Manifest
	install  integrations.Install
	dir      string
}

// LoadDir loads every integration.json under dir. A missing directory is not
// an error. Invalid manifests are returned as errors and skipped.
func LoadDir(dir string) ([]integrations.Integration, []error) {
	if dir == "" {
		return nil, nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []error{fmt.Errorf("integration dir %s: %w", dir, err)}
	}
	if !info.IsDir() {
		return nil, []error{fmt.Errorf("integration dir %s is not a directory", dir)}
	}

	var items []integrations.Integration
	var errs []error
	seenKind := make(map[string]string)
	seenPath := make(map[string]string)
	err = filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			errs = append(errs, walkErr)
			return nil
		}
		if entry.IsDir() || entry.Name() != "integration.json" {
			return nil
		}
		item, err := LoadFile(path)
		if err != nil {
			errs = append(errs, err)
			return nil
		}
		meta := item.Metadata()
		if other, ok := seenKind[meta.Kind]; ok {
			errs = append(errs, fmt.Errorf("%s: kind %q already used by %s", path, meta.Kind, other))
			return nil
		}
		if other, ok := seenPath[meta.Path]; ok {
			errs = append(errs, fmt.Errorf("%s: path %q already used by %s", path, meta.Path, other))
			return nil
		}
		seenKind[meta.Kind] = path
		seenPath[meta.Path] = path
		wrapped, err := item.Item()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			return nil
		}
		items = append(items, wrapped)
		return nil
	})
	if err != nil {
		errs = append(errs, err)
	}
	return items, errs
}

// LoadFile loads one manifest and its relative install script.
func LoadFile(path string) (Integration, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Integration{}, fmt.Errorf("%s: %w", path, err)
	}
	var m Manifest
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Integration{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return Integration{}, fmt.Errorf("%s: trailing data after manifest", path)
	}
	if err := m.normalizeAndValidate(); err != nil {
		return Integration{}, fmt.Errorf("%s: %w", path, err)
	}

	item := Integration{manifest: m, dir: filepath.Dir(path)}
	if m.Install != nil {
		install, err := buildInstall(filepath.Dir(path), m)
		if err != nil {
			return Integration{}, fmt.Errorf("%s: %w", path, err)
		}
		item.install = install
	}
	return item, nil
}

// Item returns the concrete integration. A manifest with a plugin block is
// wrapped in a process-backed client; otherwise the manifest alone is enough.
func (i Integration) Item() (integrations.Integration, error) {
	if i.manifest.Plugin == nil {
		return i, nil
	}
	spec := i.manifest.Plugin
	return plugin.New(i, plugin.Config{
		Kind:      i.manifest.Kind,
		Command:   spec.Command,
		Args:      spec.Args,
		Dir:       i.dir,
		Providers: spec.Providers,
	})
}

func (m *Manifest) normalizeAndValidate() error {
	if m.Schema != Schema {
		return fmt.Errorf("schema %q is not %q", m.Schema, Schema)
	}
	if !keyPattern.MatchString(m.Kind) {
		return fmt.Errorf("kind %q must match [a-z][a-z0-9-]*", m.Kind)
	}
	m.Category = strings.ToLower(strings.TrimSpace(m.Category))
	if m.Category == "" {
		m.Category = "other"
	}
	if !keyPattern.MatchString(m.Category) {
		return fmt.Errorf("category %q must match [a-z][a-z0-9-]*", m.Category)
	}
	if m.ID == "" {
		m.ID = m.Kind
	}
	if !keyPattern.MatchString(m.ID) {
		return fmt.Errorf("id %q must match [a-z][a-z0-9-]*", m.ID)
	}
	if m.Path == "" {
		m.Path = m.Kind
	}
	if !keyPattern.MatchString(m.Path) {
		return fmt.Errorf("path %q must match [a-z][a-z0-9-]*", m.Path)
	}
	if m.Name == "" {
		m.Name = m.Kind
	}
	if m.Class == "" {
		m.Class = "k-other"
	}
	for _, dependency := range m.Dependencies {
		if strings.TrimSpace(dependency) == "" || strings.ContainsAny(dependency, " \t\r\n") {
			return fmt.Errorf("dependency %q must be one command name", dependency)
		}
	}
	if m.MinVersion != "" && !integrations.ValidVersion(m.MinVersion) {
		return fmt.Errorf("min_version %q must be a dotted numeric version", m.MinVersion)
	}
	for i, action := range m.Actions {
		if strings.TrimSpace(action.Name) == "" || strings.ContainsAny(action.Name, " \t\r\n") {
			return fmt.Errorf("action %d has an invalid name %q", i, action.Name)
		}
		for j, field := range action.Fields {
			if field.Name == "" {
				return fmt.Errorf("action %s field %d has no name", action.Name, j)
			}
			switch field.Type {
			case "text", "number", "bool", "select", "list", "secret":
			default:
				return fmt.Errorf("action %s field %s has unsupported type %q", action.Name, field.Name, field.Type)
			}
		}
	}
	if m.Entity != nil {
		if !keyPattern.MatchString(m.Entity.Kind) {
			return fmt.Errorf("entity kind %q must match [a-z][a-z0-9-]*", m.Entity.Kind)
		}
		if m.Entity.Label == "" {
			m.Entity.Label = "Entities"
		}
	}
	for i, panel := range m.Panels {
		if panel.EntityKind == "" {
			return fmt.Errorf("panel %d has no entity_kind", i)
		}
		if len(panel.Columns) == 0 {
			return fmt.Errorf("panel %d has no columns", i)
		}
		if panel.Title == "" {
			panel.Title = panel.EntityKind
			m.Panels[i].Title = panel.Title
		}
		for _, column := range panel.Columns {
			if column.Label == "" || !validSource(column.Source) {
				return fmt.Errorf("panel %d has an invalid column %+v", i, column)
			}
		}
	}
	if m.Install != nil {
		switch m.Install.Console {
		case "", "ignored", "optional", "required":
		default:
			return fmt.Errorf("install console %q must be ignored, optional or required", m.Install.Console)
		}
	}
	if m.Plugin != nil {
		if strings.TrimSpace(m.Plugin.Command) == "" {
			return fmt.Errorf("plugin command is required")
		}
		if len(m.Plugin.Providers) == 0 {
			return fmt.Errorf("plugin must list at least one provider")
		}
		seen := make(map[string]bool, len(m.Plugin.Providers))
		for _, provider := range m.Plugin.Providers {
			if !integrations.ValidCapability(provider) {
				return fmt.Errorf("plugin provider %q is unknown", provider)
			}
			if seen[provider] {
				return fmt.Errorf("plugin provider %q is listed twice", provider)
			}
			seen[provider] = true
		}
	}
	return nil
}

func validSource(source string) bool {
	switch source {
	case "id", "name", "health":
		return true
	}
	if value, ok := strings.CutPrefix(source, "state:"); ok {
		return value != ""
	}
	if value, ok := strings.CutPrefix(source, "metric:"); ok {
		return value != ""
	}
	return false
}

func buildInstall(dir string, m Manifest) (integrations.Install, error) {
	spec := m.Install
	if spec == nil {
		return integrations.Install{}, nil
	}
	out := integrations.Install{
		Console: consoleMode(spec.Console),
		Parent:  spec.Parent,
		Accel:   spec.Accel,
		Quick:   spec.Quick,
	}
	if spec.Script != "" {
		scriptPath := filepath.Join(dir, spec.Script)
		rel, err := filepath.Rel(dir, scriptPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			return integrations.Install{}, fmt.Errorf("install script %q escapes the integration directory", spec.Script)
		}
		data, err := os.ReadFile(scriptPath)
		if err != nil {
			return integrations.Install{}, fmt.Errorf("install script: %w", err)
		}
		if len(data) == 0 {
			return integrations.Install{}, fmt.Errorf("install script %q is empty", spec.Script)
		}
		name := spec.ScriptName
		if name == "" {
			name = m.ID + ".sh"
		}
		if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
			return integrations.Install{}, fmt.Errorf("script_name %q is not a file name", name)
		}
		out.ScriptName = name
		out.Script = data
	}
	if spec.HostInstaller != "" {
		if !strings.HasPrefix(spec.HostInstaller, "/install/") {
			return integrations.Install{}, fmt.Errorf("host_installer %q must start with /install/", spec.HostInstaller)
		}
		out.Host = integrations.HostInstall{
			Installer:      spec.HostInstaller,
			UnitPattern:    spec.UnitPattern,
			SourceDir:      spec.SourceDir,
			Interface:      spec.Interface,
			SingleInstance: spec.SingleInstance,
			Result:         spec.Result,
		}
	}
	return out, nil
}

func consoleMode(value string) integrations.ConsoleMode {
	switch value {
	case "optional":
		return integrations.ConsoleOptional
	case "required":
		return integrations.ConsoleRequired
	}
	return integrations.ConsoleIgnored
}

func (i Integration) Metadata() integrations.Metadata {
	m := i.manifest
	return integrations.Metadata{
		Kind:         m.Kind,
		Category:     m.Category,
		Path:         m.Path,
		Name:         m.Name,
		Mark:         m.Mark,
		Class:        m.Class,
		Summary:      m.Summary,
		Requirements: m.Requirements,
		GuideURL:     m.GuideURL,
		Quick:        m.Quick,
		Order:        m.Order,
		GroupOrder:   m.GroupOrder,
		Hidden:       m.Hidden,
	}
}

func (i Integration) Actions() []control.Action {
	out := make([]control.Action, 0, len(i.manifest.Actions))
	for _, action := range i.manifest.Actions {
		fields := make([]control.Field, 0, len(action.Fields))
		for _, field := range action.Fields {
			fields = append(fields, control.Field{
				Name: field.Name, Label: field.Label, Type: field.Type,
				Required: field.Required, Options: field.Options,
				OptionsFrom: field.OptionsFrom, ConfirmSource: field.ConfirmSource,
				Help: field.Help,
			})
		}
		out = append(out, control.Action{
			Name: action.Name, Group: action.Group, Label: action.Label,
			Description: action.Description, Destructive: action.Destructive,
			Interruptive: action.Interruptive, LongRunning: action.LongRunning,
			SecretResults: action.SecretResults, Fields: fields,
		})
	}
	return out
}

func (i Integration) Install() integrations.Install { return i.install }

func (i Integration) GroupSummary(group string) string {
	if summary, ok := i.manifest.GroupSummaries[group]; ok {
		return summary
	}
	return integrations.DefaultGroupSummary(group)
}

func (i Integration) PrimaryMetric() string { return i.manifest.PrimaryMetric }

func (i Integration) NavNodes() []string { return i.manifest.NavNodes }

// Dependencies lists host commands that must exist before the integration can
// be enabled.
func (i Integration) Dependencies() []string {
	return append([]string(nil), i.manifest.Dependencies...)
}

// MinVersion is the oldest orchestrator build that can load the manifest.
func (i Integration) MinVersion() string { return i.manifest.MinVersion }

func (i Integration) Provides(capability string) bool {
	switch capability {
	case integrations.CapabilityEntityMeta:
		return i.manifest.Entity != nil
	case integrations.CapabilityPanels:
		return len(i.manifest.Panels) > 0
	}
	return false
}

func (i Integration) EntityMeta(project store.ProjectView) (string, int) {
	if i.manifest.Entity == nil {
		if project.Report == nil {
			return "Entities", 0
		}
		return "Entities", len(project.Report.Entities)
	}
	count := 0
	if project.Report != nil {
		for _, entity := range project.Report.Entities {
			if entity.Kind == i.manifest.Entity.Kind {
				count++
			}
		}
	}
	return i.manifest.Entity.Label, count
}

func (i Integration) Panels(project store.ProjectView) []integrations.Panel {
	out := make([]integrations.Panel, 0, len(i.manifest.Panels))
	for _, spec := range i.manifest.Panels {
		panel := integrations.Panel{Title: spec.Title, Sub: spec.Sub, Empty: spec.Empty}
		if panel.Empty == "" {
			panel.Empty = "No " + spec.EntityKind + " reported yet"
		}
		for _, column := range spec.Columns {
			panel.Columns = append(panel.Columns, integrations.PanelColumn{Label: column.Label})
		}
		if project.Report != nil {
			for _, entity := range project.Report.Entities {
				if entity.Kind != spec.EntityKind {
					continue
				}
				row := integrations.PanelRow{Class: uiview.HealthClass(entity.Health)}
				for _, column := range spec.Columns {
					row.Cells = append(row.Cells, resolveColumn(column.Source, entity))
				}
				panel.Rows = append(panel.Rows, row)
			}
		}
		out = append(out, panel)
	}
	return out
}

func resolveColumn(source string, entity info.Entity) string {
	switch source {
	case "id":
		return entity.ID
	case "name":
		if entity.Name != "" {
			return entity.Name
		}
		return entity.ID
	case "health":
		return uiview.HealthLabel(entity.Health)
	}
	if key, ok := strings.CutPrefix(source, "state:"); ok {
		for _, state := range entity.States {
			if state.Key == key {
				return uiview.State(state.Value)
			}
		}
		return ""
	}
	if key, ok := strings.CutPrefix(source, "metric:"); ok {
		for _, metric := range entity.Metrics {
			if metric.Key == key {
				return uiview.Metric(metric)
			}
		}
		return ""
	}
	return ""
}
