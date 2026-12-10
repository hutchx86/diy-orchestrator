// Package integrations defines the UI and install contract for one diy-suite
// integration. Each integration lives in its own subpackage and implements
// Integration; the core pages ask the registry instead of switching on a kind.
package integrations

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

// ConsoleMode says whether an integration uses a Protect console address.
type ConsoleMode int

const (
	ConsoleIgnored ConsoleMode = iota
	ConsoleOptional
	ConsoleRequired
)

// String returns the manifest spelling.
func (m ConsoleMode) String() string {
	switch m {
	case ConsoleOptional:
		return "optional"
	case ConsoleRequired:
		return "required"
	default:
		return "ignored"
	}
}

// Metadata is what the deployment catalog and grouping need.
type Metadata struct {
	Kind         string
	Category     string
	Path         string
	Name         string
	Mark         string
	Class        string
	Summary      string
	Requirements string
	GuideURL     string
	Quick        bool
	Order        int
	GroupOrder   int
	// Hidden modules own UI and actions but are not deployment types, such as
	// the host manager.
	Hidden bool
}

// HostInstall describes what the host agent needs to install a deployment.
type HostInstall struct {
	Installer string
	// UnitPattern uses one %s for the instance name. A pattern without %s is a
	// fixed unit, as diy-sdwan's hub is.
	UnitPattern    string
	SourceDir      string
	Interface      string
	SingleInstance bool
	// Result is merged into the host.deploy result so the UI can show the
	// integration's own endpoint or credential file.
	Result map[string]string
}

// Unit returns the systemd unit name for an instance.
func (h HostInstall) Unit(instance string) string {
	if strings.Contains(h.UnitPattern, "%s") {
		return fmt.Sprintf(h.UnitPattern, instance)
	}
	return h.UnitPattern
}

// Install is the operator-facing install surface of an integration.
type Install struct {
	ScriptName string
	Script     []byte
	Console    ConsoleMode
	Parent     bool
	Accel      bool
	Quick      bool
	Host       HostInstall
}

// Integration is one installable diy-suite project.
type Integration interface {
	Metadata() Metadata
	Actions() []control.Action
	Install() Install
	GroupSummary(group string) string
	PrimaryMetric() string
	// NavNodes are the core navigation nodes this integration contributes to.
	// A gated node appears only while at least one enabled integration lists it.
	NavNodes() []string
}

// ManagedIntegration is implemented by an integration whose code runs as a
// separate process. The server starts it when the integration is enabled and
// stops it when disabled or at shutdown.
type ManagedIntegration interface {
	Start() error
	Stop() error
	Running() bool
}

// SiteProvider is implemented by integrations whose deployment page is
// site-first, such as diy-sdwan.
type SiteProvider interface {
	Sites(store.ProjectView) []Site
	ExposureEditor(store.ProjectView, Site) ExposureView
	Routes(store.ProjectView, Site) []RouteView
}

// CameraProvider is implemented by integrations with a camera grid.
type CameraProvider interface {
	Cameras(store.ProjectView) []Camera
	ApplyCameraNames([]Camera, map[string]string)
}

// InferenceProvider is implemented by integrations with an inference panel.
type InferenceProvider interface {
	Inference(store.ProjectView) *Inference
}

// EntityMetaProvider names the sub-entities that matter for the kind.
type EntityMetaProvider interface {
	EntityMeta(store.ProjectView) (label string, count int)
}

// Optional capabilities a plugin or a manifest-backed integration can provide.
// The registry gates each provider getter on this list, so an item that
// implements every interface does not claim every capability.
const (
	CapabilityEntityMeta = "entity_meta"
	CapabilityPanels     = "panels"
	CapabilitySites      = "sites"
	CapabilityCameras    = "cameras"
	CapabilityInference  = "inference"
)

// OptionalCapabilities is the complete set, in a stable order.
var OptionalCapabilities = []string{
	CapabilityEntityMeta,
	CapabilityPanels,
	CapabilitySites,
	CapabilityCameras,
	CapabilityInference,
}

// CapabilityProvider declares which optional providers an integration supports.
// Items that implement it are not inferred from their method set.
type CapabilityProvider interface {
	Provides(capability string) bool
}

// ValidCapability reports whether name is a known optional capability.
func ValidCapability(name string) bool {
	for _, capability := range OptionalCapabilities {
		if capability == name {
			return true
		}
	}
	return false
}

func integrationCapabilities(item Integration) map[string]bool {
	caps := make(map[string]bool, len(OptionalCapabilities))
	if provider, ok := item.(CapabilityProvider); ok {
		for _, capability := range OptionalCapabilities {
			if provider.Provides(capability) {
				caps[capability] = true
			}
		}
		return caps
	}
	if _, ok := item.(EntityMetaProvider); ok {
		caps[CapabilityEntityMeta] = true
	}
	if _, ok := item.(PanelProvider); ok {
		caps[CapabilityPanels] = true
	}
	if _, ok := item.(SiteProvider); ok {
		caps[CapabilitySites] = true
	}
	if _, ok := item.(CameraProvider); ok {
		caps[CapabilityCameras] = true
	}
	if _, ok := item.(InferenceProvider); ok {
		caps[CapabilityInference] = true
	}
	return caps
}

// PanelColumn is one column in a generic integration panel.
type PanelColumn struct {
	Label string `json:"label"`
}

// PanelRow is one row in a generic integration panel.
type PanelRow struct {
	Cells []string `json:"cells"`
	Class string   `json:"class,omitempty"`
}

// Panel is a generic table the core can render for an integration that only
// supplies a manifest. No integration-specific template is needed.
type Panel struct {
	Title   string        `json:"title"`
	Sub     string        `json:"sub,omitempty"`
	Empty   string        `json:"empty,omitempty"`
	Columns []PanelColumn `json:"columns"`
	Rows    []PanelRow    `json:"rows"`
}

// PanelProvider is implemented by integrations that render generic panels.
type PanelProvider interface {
	Panels(store.ProjectView) []Panel
}

// Registry resolves a kind to its integration. Disabling a kind hides it from
// the catalog and every provider lookup without changing the validated set.
type Registry struct {
	mu       sync.RWMutex
	items    []Integration
	byKind   map[string]Integration
	byPath   map[string]Integration
	enabled  map[string]bool
	blocked  map[string]string
	provides map[string]map[string]bool
}

// New validates the integration set. A bad catalog is a startup error, not a
// runtime surprise.
func New(items ...Integration) (*Registry, error) {
	r := &Registry{
		byKind:   make(map[string]Integration, len(items)),
		byPath:   make(map[string]Integration, len(items)),
		enabled:  make(map[string]bool, len(items)),
		blocked:  make(map[string]string, len(items)),
		provides: make(map[string]map[string]bool, len(items)),
	}
	installers := make(map[string]string)
	for _, item := range items {
		if err := validateIntegration(item, r.byKind, r.byPath, installers); err != nil {
			return nil, err
		}
		meta := item.Metadata()
		r.items = append(r.items, item)
		r.byKind[meta.Kind] = item
		r.byPath[meta.Path] = item
		r.enabled[meta.Kind] = true
		r.provides[meta.Kind] = integrationCapabilities(item)
	}
	r.sortLocked()
	return r, nil
}

func validateIntegration(item Integration, byKind, byPath map[string]Integration, installers map[string]string) error {
	meta := item.Metadata()
	if meta.Kind == "" || meta.Path == "" || meta.Name == "" {
		return fmt.Errorf("integration %q has incomplete metadata", meta.Kind)
	}
	if meta.Class == "" {
		return fmt.Errorf("integration %q has no kind class", meta.Kind)
	}
	if _, ok := byKind[meta.Kind]; ok {
		return fmt.Errorf("integration %q is registered twice", meta.Kind)
	}
	if _, ok := byPath[meta.Path]; ok {
		return fmt.Errorf("integration path %q is registered twice", meta.Path)
	}
	install := item.Install()
	if install.ScriptName != "" {
		if len(install.Script) == 0 {
			return fmt.Errorf("integration %q has an empty installer", meta.Kind)
		}
		if owner, ok := installers[install.ScriptName]; ok {
			return fmt.Errorf("installer %q is used by both %s and %s", install.ScriptName, owner, meta.Kind)
		}
		installers[install.ScriptName] = meta.Kind
	}
	if install.Host.Installer != "" {
		if owner, ok := installers[install.Host.Installer]; ok {
			return fmt.Errorf("host installer %q is used by both %s and %s", install.Host.Installer, owner, meta.Kind)
		}
		installers[install.Host.Installer] = meta.Kind
	}
	return nil
}

func (r *Registry) sortLocked() {
	sort.SliceStable(r.items, func(i, j int) bool {
		a, b := r.items[i].Metadata(), r.items[j].Metadata()
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Kind < b.Kind
	})
}

// Add registers integrations discovered after startup. Existing kinds are
// skipped so a rescan is idempotent. New kinds start enabled; the caller can
// disable or block them before they are shown. Validation is atomic: a bad
// item leaves the registry unchanged.
func (r *Registry) Add(items ...Integration) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	byKind := make(map[string]Integration, len(r.byKind)+len(items))
	for kind, item := range r.byKind {
		byKind[kind] = item
	}
	byPath := make(map[string]Integration, len(r.byPath)+len(items))
	for path, item := range r.byPath {
		byPath[path] = item
	}
	installers := make(map[string]string)
	for _, item := range r.items {
		install := item.Install()
		if install.ScriptName != "" {
			installers[install.ScriptName] = item.Metadata().Kind
		}
		if install.Host.Installer != "" {
			installers[install.Host.Installer] = item.Metadata().Kind
		}
	}

	staged := make([]Integration, 0, len(items))
	for _, item := range items {
		meta := item.Metadata()
		if _, exists := byKind[meta.Kind]; exists {
			continue
		}
		if err := validateIntegration(item, byKind, byPath, installers); err != nil {
			return nil, err
		}
		byKind[meta.Kind] = item
		byPath[meta.Path] = item
		staged = append(staged, item)
	}

	added := make([]string, 0, len(staged))
	for _, item := range staged {
		meta := item.Metadata()
		r.items = append(r.items, item)
		r.byKind[meta.Kind] = item
		r.byPath[meta.Path] = item
		r.enabled[meta.Kind] = true
		r.provides[meta.Kind] = integrationCapabilities(item)
		added = append(added, meta.Kind)
	}
	r.sortLocked()
	return added, nil
}

// SetEnabled hides or restores an integration without rebuilding the registry.
// A blocked integration cannot be enabled until the process restarts.
func (r *Registry) SetEnabled(kind string, enabled bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byKind[kind]; !ok {
		return fmt.Errorf("unknown integration %q", kind)
	}
	if enabled {
		if reason := r.blocked[kind]; reason != "" {
			return fmt.Errorf("integration %q cannot be enabled: %s", kind, reason)
		}
	}
	r.enabled[kind] = enabled
	return nil
}

// SetBlocked marks a registered integration as unloadable until the process
// restarts. The reason is shown on Settings and is reused by SetEnabled.
func (r *Registry) SetBlocked(kind, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byKind[kind]; !ok {
		return fmt.Errorf("unknown integration %q", kind)
	}
	if strings.TrimSpace(reason) == "" {
		delete(r.blocked, kind)
		return nil
	}
	r.blocked[kind] = reason
	return nil
}

// Blocked returns the restart reason for a kind, or an empty string.
func (r *Registry) Blocked(kind string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.blocked[kind]
}

// Integration returns a registered integration regardless of enabled state.
func (r *Registry) Integration(kind string) (Integration, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.byKind[kind]
	return item, ok
}

// Managed returns the process-backed integration for a kind.
func (r *Registry) Managed(kind string) (ManagedIntegration, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.byKind[kind]
	if !ok {
		return nil, false
	}
	managed, ok := item.(ManagedIntegration)
	return managed, ok
}

// ManagedAll returns every process-backed integration, for shutdown.
func (r *Registry) ManagedAll() []ManagedIntegration {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ManagedIntegration, 0)
	for _, item := range r.items {
		if managed, ok := item.(ManagedIntegration); ok {
			out = append(out, managed)
		}
	}
	return out
}

// IntegrationStatus is one Settings row.
type IntegrationStatus struct {
	Metadata Metadata
	Enabled  bool
	Blocked  string
}

// Status returns every registered integration in display order.
func (r *Registry) Status() []IntegrationStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]IntegrationStatus, 0, len(r.items))
	for _, item := range r.items {
		meta := item.Metadata()
		out = append(out, IntegrationStatus{
			Metadata: meta,
			Enabled:  r.enabled[meta.Kind],
			Blocked:  r.blocked[meta.Kind],
		})
	}
	return out
}

// DisabledKinds returns the explicitly disabled kinds, for persistence.
func (r *Registry) DisabledKinds() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0)
	for _, item := range r.items {
		kind := item.Metadata().Kind
		// A blocked integration is off because the process cannot load it yet,
		// not because the operator chose that. Do not persist it as a choice.
		if !r.enabled[kind] && r.blocked[kind] == "" {
			out = append(out, kind)
		}
	}
	sort.Strings(out)
	return out
}

// Enabled reports whether a kind is currently visible.
func (r *Registry) Enabled(kind string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.enabled[kind]
}

// Registered reports whether a kind exists in the registry, enabled or not.
func (r *Registry) Registered(kind string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.byKind[kind]
	return ok
}

func (r *Registry) enabledLocked(kind string) bool {
	_, known := r.byKind[kind]
	return known && r.enabled[kind]
}

// ReferencesNode reports whether an enabled integration contributes to a nav
// node.
func (r *Registry) ReferencesNode(nodeKey string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, item := range r.items {
		if !r.enabled[item.Metadata().Kind] {
			continue
		}
		for _, key := range item.NavNodes() {
			if key == nodeKey {
				return true
			}
		}
	}
	return false
}

// Get returns the integration for a kind.
func (r *Registry) Get(kind string) (Integration, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.byKind[kind]
	if !ok || !r.enabled[kind] {
		return nil, false
	}
	return item, true
}

// Kinds returns every registered kind, enabled or not.
func (r *Registry) Kinds() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.items))
	for _, item := range r.items {
		out = append(out, item.Metadata().Kind)
	}
	return out
}

// Types returns the enabled deployment catalog in display order.
func (r *Registry) Types() []Metadata {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Metadata, 0, len(r.items))
	for _, item := range r.items {
		meta := item.Metadata()
		if meta.Hidden || !r.enabled[meta.Kind] {
			continue
		}
		out = append(out, meta)
	}
	return out
}

// ByPath returns the deployment type for a setup path.
func (r *Registry) ByPath(path string) (Metadata, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.byPath[path]
	if !ok || !r.enabled[item.Metadata().Kind] {
		return Metadata{}, false
	}
	meta := item.Metadata()
	if meta.Hidden {
		return Metadata{}, false
	}
	return meta, true
}

// Actions returns a copy of the kind's action catalog.
func (r *Registry) Actions(kind string) []control.Action {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.byKind[kind]
	if !ok || !r.enabled[kind] {
		return nil
	}
	actions := item.Actions()
	return append([]control.Action(nil), actions...)
}

// FindAction returns one action from a kind's catalog.
func (r *Registry) FindAction(kind, name string) (control.Action, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.byKind[kind]
	if !ok || !r.enabled[kind] {
		return control.Action{}, false
	}
	for _, action := range item.Actions() {
		if action.Name == name {
			return action, true
		}
	}
	return control.Action{}, false
}

// Install returns the install surface for a kind.
func (r *Registry) Install(kind string) (Install, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.byKind[kind]
	if !ok || !r.enabled[kind] {
		return Install{}, false
	}
	return item.Install(), true
}

// Installs returns every enabled non-empty installer so the web layer can
// register the /install routes.
func (r *Registry) Installs() []Install {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Install, 0, len(r.items))
	for _, item := range r.items {
		if !r.enabled[item.Metadata().Kind] {
			continue
		}
		if install := item.Install(); install.ScriptName != "" {
			out = append(out, install)
		}
	}
	return out
}

// HostDeployKinds returns the enabled integrations the host agent can install.
func (r *Registry) HostDeployKinds() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.items))
	for _, item := range r.items {
		if !r.enabled[item.Metadata().Kind] {
			continue
		}
		if item.Install().Host.Installer != "" {
			out = append(out, item.Metadata().Kind)
		}
	}
	return out
}

// KindOrder returns enabled kinds in deployment-group order.
func (r *Registry) KindOrder() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]Integration, 0, len(r.items))
	for _, item := range r.items {
		meta := item.Metadata()
		if meta.Hidden || !r.enabled[meta.Kind] {
			continue
		}
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].Metadata(), items[j].Metadata()
		if a.GroupOrder != b.GroupOrder {
			return a.GroupOrder < b.GroupOrder
		}
		return a.Kind < b.Kind
	})
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.Metadata().Kind)
	}
	return out
}

// Class returns the CSS class for a kind.
func (r *Registry) Class(kind string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.enabledLocked(kind) {
		return r.byKind[kind].Metadata().Class
	}
	return "k-other"
}

// PrimaryMetric returns the metric shown in the fleet sparkline.
func (r *Registry) PrimaryMetric(kind string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.enabledLocked(kind) {
		return r.byKind[kind].PrimaryMetric()
	}
	return ""
}

// GroupSummary returns the one-line summary above an action group.
func (r *Registry) GroupSummary(kind, group string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.enabledLocked(kind) {
		return r.byKind[kind].GroupSummary(group)
	}
	return DefaultGroupSummary(group)
}

// GuideURL returns the setup guide for a kind.
func (r *Registry) GuideURL(kind string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.enabledLocked(kind) {
		if guide := r.byKind[kind].Metadata().GuideURL; guide != "" {
			return guide
		}
	}
	if strings.HasPrefix(kind, "diy-") {
		return "https://github.com/hutchx86/" + kind
	}
	return ""
}

// Sites returns the site provider for a kind.
func (r *Registry) Sites(kind string) (SiteProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.enabledLocked(kind) || !r.provides[kind][CapabilitySites] {
		return nil, false
	}
	provider, ok := r.byKind[kind].(SiteProvider)
	return provider, ok
}

// Cameras returns the camera provider for a kind.
func (r *Registry) Cameras(kind string) (CameraProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.enabledLocked(kind) || !r.provides[kind][CapabilityCameras] {
		return nil, false
	}
	provider, ok := r.byKind[kind].(CameraProvider)
	return provider, ok
}

// InferenceFor returns the inference provider for a kind.
func (r *Registry) InferenceFor(kind string) (InferenceProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.enabledLocked(kind) || !r.provides[kind][CapabilityInference] {
		return nil, false
	}
	provider, ok := r.byKind[kind].(InferenceProvider)
	return provider, ok
}

// PanelsFor returns the generic panel provider for a kind.
func (r *Registry) PanelsFor(kind string) (PanelProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.enabledLocked(kind) || !r.provides[kind][CapabilityPanels] {
		return nil, false
	}
	provider, ok := r.byKind[kind].(PanelProvider)
	return provider, ok
}

// EntityMetaFor returns the entity label provider for a kind.
func (r *Registry) EntityMetaFor(kind string) (EntityMetaProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.enabledLocked(kind) || !r.provides[kind][CapabilityEntityMeta] {
		return nil, false
	}
	provider, ok := r.byKind[kind].(EntityMetaProvider)
	return provider, ok
}

// DefaultGroupSummary is the core wording for the shared action groups.
func DefaultGroupSummary(group string) string {
	switch group {
	case "Sites":
		return "Add, edit, sync, show config, delete."
	case "Routing":
		return "Enable or disable routes per peer."
	case "Settings":
		return "Report interval."
	case "Advanced":
		return "Apply the hub config."
	case "Instances":
		return "Create, restart, rename, destroy, list."
	case "Host":
		return "Update the agent, deploy and uninstall integrations."
	case "Status":
		return "Wake the agent and retry now."
	}
	return "Deployment actions."
}

// Camera is one row in a camera grid.
type Camera struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MAC         string `json:"mac,omitempty"`
	Health      string `json:"health,omitempty"`
	HealthLabel string `json:"health_label,omitempty"`
	HealthClass string `json:"health_class,omitempty"`
	FPS         string `json:"fps,omitempty"`
	Inference   string `json:"inference,omitempty"`
	Detections  string `json:"detections,omitempty"`
	Plates      string `json:"plates,omitempty"`
	Faces       string `json:"faces,omitempty"`
	Stream      string `json:"stream,omitempty"`
	IP          string `json:"ip,omitempty"`
	Offline     string `json:"offline,omitempty"`
}

// CamerasConnected counts cameras that are neither failed nor offline.
func CamerasConnected(cameras []Camera) int {
	n := 0
	for _, camera := range cameras {
		if camera.Health != "error" && camera.Offline == "" {
			n++
		}
	}
	return n
}

// Site is one SD-WAN site row.
type Site struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Role           string          `json:"role,omitempty"`
	Health         string          `json:"health,omitempty"`
	HealthLabel    string          `json:"health_label,omitempty"`
	HealthClass    string          `json:"health_class,omitempty"`
	Sync           string          `json:"sync,omitempty"`
	Peers          string          `json:"peers,omitempty"`
	RX             string          `json:"rx,omitempty"`
	TX             string          `json:"tx,omitempty"`
	Handshake      string          `json:"handshake,omitempty"`
	Subnets        string          `json:"subnets,omitempty"`
	DisabledPeers  []string        `json:"disabled_peers,omitempty"`
	RoutesKnown    bool            `json:"routes_known,omitempty"`
	RoutesDisabled bool            `json:"routes_disabled,omitempty"`
	CertStatus     string          `json:"cert_status,omitempty"`
	CertChanged    bool            `json:"cert_changed,omitempty"`
	Exposure       string          `json:"exposure,omitempty"`
	ExposurePolicy *ExposurePolicy `json:"exposure_policy,omitempty"`
	SubnetsList    []string        `json:"subnets_list,omitempty"`
	ConsoleCertURL string          `json:"console_cert_url,omitempty"`
	Endpoint       string          `json:"endpoint,omitempty"`
	Kind           string          `json:"kind,omitempty"`
	Fritz          bool            `json:"fritz,omitempty"`
	Hub            bool            `json:"hub,omitempty"`
}

// PeerExposure is one peer in an exposure policy.
type PeerExposure struct {
	SiteID     string   `json:"siteId"`
	AllSubnets bool     `json:"allSubnets"`
	Subnets    []string `json:"subnets"`
}

// ExposurePolicy is the reported SD-WAN exposure policy.
type ExposurePolicy struct {
	EgressAll  bool           `json:"egressAll"`
	Egress     []PeerExposure `json:"egress"`
	IngressAll bool           `json:"ingressAll"`
	Ingress    []PeerExposure `json:"ingress"`
}

// ExposurePeerView is one editable peer in the exposure editor.
type ExposurePeerView struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Subnets  []string        `json:"subnets"`
	Selected bool            `json:"selected"`
	Egress   map[string]bool `json:"egress"`
	Ingress  map[string]bool `json:"ingress"`
}

// ExposureView is the exposure editor model.
type ExposureView struct {
	Open  bool               `json:"open"`
	Peers []ExposurePeerView `json:"peers"`
}

// RouteView is one row in the route override table.
type RouteView struct {
	PeerID   string `json:"peer_id"`
	PeerName string `json:"peer_name"`
	Subnets  string `json:"subnets"`
	Disabled bool   `json:"disabled"`
}

// FindSite returns a site by ID.
func FindSite(sites []Site, id string) (Site, bool) {
	for _, site := range sites {
		if site.ID == id {
			return site, true
		}
	}
	return Site{}, false
}

// ExposureEditor builds the exposure editor from all reported sites.
func ExposureEditor(sites []Site, site Site) ExposureView {
	out := ExposureView{
		Open: site.ExposurePolicy == nil ||
			(site.ExposurePolicy.EgressAll && site.ExposurePolicy.IngressAll),
	}
	for _, peer := range sites {
		if peer.ID == site.ID || strings.EqualFold(peer.Role, "hub") {
			continue
		}
		v := ExposurePeerView{
			ID: peer.ID, Name: peer.Name, Subnets: peer.SubnetsList,
			Egress: map[string]bool{}, Ingress: map[string]bool{},
		}
		if !out.Open {
			for _, entry := range site.ExposurePolicy.Egress {
				if entry.SiteID != peer.ID {
					continue
				}
				v.Selected = true
				if entry.AllSubnets {
					for _, subnet := range peer.SubnetsList {
						v.Egress[subnet] = true
					}
				} else {
					for _, subnet := range entry.Subnets {
						v.Egress[subnet] = true
					}
				}
			}
			for _, entry := range site.ExposurePolicy.Ingress {
				if entry.SiteID != peer.ID {
					continue
				}
				v.Selected = true
				if entry.AllSubnets {
					for _, subnet := range site.SubnetsList {
						v.Ingress[subnet] = true
					}
				} else {
					for _, subnet := range entry.Subnets {
						v.Ingress[subnet] = true
					}
				}
			}
		}
		out.Peers = append(out.Peers, v)
	}
	return out
}

// Routes builds the route override table for one site.
func Routes(sites []Site, site Site) []RouteView {
	disabled := make(map[string]bool, len(site.DisabledPeers))
	for _, id := range site.DisabledPeers {
		disabled[id] = true
	}
	out := make([]RouteView, 0)
	for _, peer := range sites {
		if peer.ID == site.ID || peer.Hub || !site.ExposureSelects(peer.ID) {
			continue
		}
		allowed := make([]string, 0, len(peer.SubnetsList))
		for _, subnet := range peer.SubnetsList {
			if site.EgressAllows(peer.ID, subnet) && peer.IngressAllows(site.ID, subnet) {
				allowed = append(allowed, subnet)
			}
		}
		subnets := "not reported"
		if len(allowed) > 0 {
			subnets = strings.Join(allowed, ", ")
		} else if len(peer.SubnetsList) > 0 {
			continue
		}
		out = append(out, RouteView{
			PeerID:   peer.ID,
			PeerName: peer.Name,
			Subnets:  subnets,
			Disabled: disabled[peer.ID],
		})
	}
	return out
}

// ExposureSelects reports whether the peer is selected by the exposure policy.
func (s Site) ExposureSelects(remoteID string) bool {
	if s.ExposurePolicy == nil || (s.ExposurePolicy.EgressAll && s.ExposurePolicy.IngressAll) {
		return true
	}
	egress := s.ExposurePolicy.EgressAll || hasPeerExposure(s.ExposurePolicy.Egress, remoteID)
	ingress := s.ExposurePolicy.IngressAll || hasPeerExposure(s.ExposurePolicy.Ingress, remoteID)
	return egress && ingress
}

// EgressAllows reports whether the policy permits the subnet to the peer.
func (s Site) EgressAllows(remoteID, subnet string) bool {
	if s.ExposurePolicy == nil || s.ExposurePolicy.EgressAll {
		return true
	}
	return peerAllowsSubnet(s.ExposurePolicy.Egress, remoteID, subnet)
}

// IngressAllows reports whether the peer may reach the subnet here.
func (s Site) IngressAllows(remoteID, subnet string) bool {
	if s.ExposurePolicy == nil || s.ExposurePolicy.IngressAll {
		return true
	}
	return peerAllowsSubnet(s.ExposurePolicy.Ingress, remoteID, subnet)
}

func hasPeerExposure(entries []PeerExposure, remoteID string) bool {
	for _, entry := range entries {
		if entry.SiteID == remoteID {
			return true
		}
	}
	return false
}

func peerAllowsSubnet(entries []PeerExposure, remoteID, subnet string) bool {
	for _, entry := range entries {
		if entry.SiteID != remoteID {
			continue
		}
		if entry.AllSubnets {
			return true
		}
		for _, allowed := range entry.Subnets {
			if allowed == subnet {
				return true
			}
		}
	}
	return false
}

// FilterSubnets keeps only the subnets the peer actually advertises.
func FilterSubnets(want, allowed []string) []string {
	ok := make(map[string]bool, len(allowed))
	for _, subnet := range allowed {
		ok[subnet] = true
	}
	out := make([]string, 0, len(want))
	for _, subnet := range want {
		if ok[subnet] {
			out = append(out, subnet)
		}
	}
	return out
}

// InferenceMetric is one value in an inference panel.
type InferenceMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Inference is the integration-owned inference panel.
type Inference struct {
	Title   string            `json:"title"`
	Sub     string            `json:"sub,omitempty"`
	Metrics []InferenceMetric `json:"metrics"`
}
