package web

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/info"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type fleetData struct {
	baseData
	HealthyCount  int
	DegradedCount int
	Devices       []deviceView
}

type deviceView struct {
	ID          string
	Name        string
	Sub         string
	Kind        string
	KindClass   string
	KindLabel   string
	Health      string
	HealthClass string
	HealthLabel string
	Metrics     []metricView
	States      []stateView
	EntityCount int
	Footer      string
	SparkLine   string
	SparkArea   string
	Stale       bool
	Error       string
	LastReport  string
	Alert       bool
}

type metricView struct {
	Label string
	Value string
}

type stateView struct {
	Label    string
	Value    string
	Severity string
}

// buildDevices renders the fleet and returns healthy, degraded and alert
// counts.
func (s *Server) buildDevices(projects []store.ProjectView) ([]deviceView, int, int, int) {
	now := s.now()
	devices := make([]deviceView, 0, len(projects))
	healthy, degraded, alerts := 0, 0, 0
	for _, p := range projects {
		v := s.deviceView(p, now)
		if v.Health == "ok" && !v.Stale {
			healthy++
		} else {
			degraded++
		}
		if v.Stale || v.Health == "error" || v.Alert {
			alerts++
		}
		devices = append(devices, v)
	}
	return devices, healthy, degraded, alerts
}

func (s *Server) deviceView(p store.ProjectView, now time.Time) deviceView {
	v := deviceView{
		ID:          p.ID,
		Name:        p.Name,
		Kind:        p.Kind,
		KindClass:   kindClass(p.Kind),
		KindLabel:   p.Kind,
		Health:      "unknown",
		HealthClass: "warn",
		HealthLabel: "Awaiting",
		Stale:       true,
		Footer:      "no report yet",
	}
	if p.Kind == "" {
		v.KindLabel = "project"
		v.KindClass = "k-other"
	}
	if p.Report == nil {
		v.Sub = "waiting for the first report"
		return v
	}

	d := p.Report
	if d.Instance.Name != "" {
		v.Name = d.Instance.Name
	}
	v.Sub = p.Name
	if d.Instance.Address != "" {
		v.Sub += " · " + d.Instance.Address
	}
	v.Kind = d.Kind
	v.KindClass = kindClass(d.Kind)
	v.KindLabel = d.Kind
	v.Health = d.Instance.Health
	v.HealthClass = healthClass(d.Instance.Health)
	v.HealthLabel = healthLabel(d.Instance.Health)

	for _, m := range d.Metrics {
		if len(v.Metrics) == 3 {
			break
		}
		v.Metrics = append(v.Metrics, metricView{Label: metricLabel(m), Value: formatMetric(m)})
	}
	for _, st := range d.States {
		v.States = append(v.States, stateView{
			Label: st.Label, Value: formatState(st.Value), Severity: st.Severity,
		})
		if st.Severity == "warn" || st.Severity == "error" {
			v.Alert = true
		}
	}
	for _, ent := range d.Entities {
		if ent.Health == "error" {
			v.Alert = true
		}
		for _, st := range ent.States {
			if st.Severity == "warn" || st.Severity == "error" {
				v.Alert = true
			}
		}
	}
	v.EntityCount = len(d.Entities)

	if p.LastReportAt != nil {
		age := now.Sub(*p.LastReportAt)
		if age < 0 {
			age = 0
		}
		v.Stale = age > s.cfg.StaleAfter
		v.LastReport = shortDuration(age)
		if v.Stale {
			v.Footer = fmt.Sprintf("stale, last report %s ago", v.LastReport)
		} else {
			v.Footer = fmt.Sprintf("%d entities, reported %s ago", v.EntityCount, v.LastReport)
		}
	}
	points := history(p.History, primaryKey(d.Kind))
	v.SparkLine, v.SparkArea = spark(points)
	return v
}

type deploymentsData struct {
	baseData
	Endpoint string
	Error    string
	Groups   []deploymentGroup
}

type deploymentGroup struct {
	Name        string
	Count       int
	AddPath     string
	Deployments []deploymentRow
}

type deploymentRow struct {
	ID         string
	DisplayID  string
	Name       string
	Kind       string
	LastReport string
	Stale      bool
	Keys       []keyRow
}

// displayProjectID is the human-facing form of a project ID: the prj_ prefix
// is noise in the UI, while URLs and the API keep the full identifier.
func displayProjectID(id string) string { return strings.TrimPrefix(id, "prj_") }

type keyRow struct {
	ID       string
	Name     string
	Scopes   string
	Created  string
	Expires  string
	LastUsed string
	Status   string
	Active   bool
	Renewal  string
}

type createdData struct {
	baseData
	Action       string
	ProjectName  string
	Kind         string
	Endpoint     string
	APIKey       string
	ControlKey   string
	Mode         string
	Command      string
	GuideURL     string
	Console      string
	InstanceName string
	TokenExpires string
}

func (s *Server) deploymentsData(w http.ResponseWriter, r *http.Request, projects []store.ProjectView, errMsg string) deploymentsData {
	base := s.newBase(w, r, "Deployments", fmt.Sprintf("%d enrolled", len(projects)), "deployments")
	base.BackURL = "/"
	base.DevicesCount = len(projects)
	alerts := 0
	rows := make([]deploymentRow, 0, len(projects))
	now := s.now()
	window := s.cfg.Store.KeyRenewWindow()
	for _, p := range projects {
		row := deploymentRow{ID: p.ID, DisplayID: displayProjectID(p.ID), Name: p.Name, Kind: p.Kind, LastReport: "never"}
		if p.Kind == "" && p.Report != nil {
			row.Kind = p.Report.Kind
		}
		if p.LastReportAt != nil {
			age := now.Sub(*p.LastReportAt)
			if age < 0 {
				age = 0
			}
			row.LastReport = shortDuration(age) + " ago"
			row.Stale = age > s.cfg.StaleAfter
		} else {
			row.Stale = true
		}
		if row.Stale {
			alerts++
		}
		row.Keys = keyRows(p, now, window)
		rows = append(rows, row)
	}
	base.AlertCount = alerts
	return deploymentsData{
		baseData: base,
		Endpoint: s.reportEndpoint(r),
		Error:    errMsg,
		Groups:   groupDeployments(rows),
	}
}

func keyRows(project store.ProjectView, now time.Time, window time.Duration) []keyRow {
	rows := make([]keyRow, 0, len(project.Keys))
	for _, k := range project.Keys {
		kr := keyRow{
			ID:       k.ID,
			Name:     k.Name,
			Scopes:   strings.Join(k.Scopes, ", "),
			Created:  k.CreatedAt.Format("2006-01-02"),
			Expires:  "never",
			LastUsed: "never",
			Status:   "active",
			Active:   true,
		}
		if k.ExpiresAt != nil {
			kr.Expires = k.ExpiresAt.Format("2006-01-02")
			if !now.Before(*k.ExpiresAt) {
				kr.Status = "expired"
				kr.Active = false
			}
		}
		if k.LastUsedAt != nil {
			kr.LastUsed = shortDuration(now.Sub(*k.LastUsedAt)) + " ago"
		}
		if k.RevokedAt != nil {
			kr.Status = "revoked"
			kr.Active = false
		}
		if k.ExpiresAt != nil && k.RevokedAt == nil && now.Before(*k.ExpiresAt) {
			renewAfter := k.ExpiresAt.Add(-window)
			if now.Before(renewAfter) {
				kr.Renewal = "auto-renews " + renewAfter.Format("2006-01-02")
			} else {
				kr.Renewal = "renews on next use"
			}
		}
		rows = append(rows, kr)
	}
	return rows
}

func groupDeployments(rows []deploymentRow) []deploymentGroup {
	order := []string{"diy-sdwan", "diy-key", "diy-port", "diy-switch", "diy-phone", "Unassigned"}
	known := make(map[string]bool, len(order))
	for _, name := range order {
		known[name] = true
	}

	groups := make(map[string]*deploymentGroup)
	var extras []string
	seenExtra := make(map[string]bool)
	for _, row := range rows {
		name := row.Kind
		if name == "" {
			name = "Unassigned"
		}
		g := groups[name]
		if g == nil {
			g = &deploymentGroup{Name: name}
			if typ, ok := findDeploymentType(name); ok {
				g.AddPath = "/setup/" + typ.Path
			}
			groups[name] = g
			if !known[name] && !seenExtra[name] {
				extras = append(extras, name)
				seenExtra[name] = true
			}
		}
		g.Deployments = append(g.Deployments, row)
		g.Count++
	}

	sort.Strings(extras)
	out := make([]deploymentGroup, 0, len(groups))
	for _, name := range order {
		if g := groups[name]; g != nil {
			out = append(out, *g)
		}
	}
	for _, name := range extras {
		out = append(out, *groups[name])
	}
	return out
}

func kindClass(kind string) string {
	switch kind {
	case "diy-sdwan":
		return "k-sdwan"
	case "diy-key":
		return "k-key"
	case "diy-port":
		return "k-port"
	case "diy-switch":
		return "k-switch"
	case "diy-phone":
		return "k-phone"
	}
	return "k-other"
}

func healthClass(h string) string {
	switch h {
	case "ok":
		return "ok"
	case "degraded":
		return "warn"
	case "error":
		return "bad"
	}
	return "warn"
}

func healthLabel(h string) string {
	switch h {
	case "ok":
		return "Healthy"
	case "degraded":
		return "Degraded"
	case "error":
		return "Error"
	}
	return "Unknown"
}

func metricLabel(m info.Metric) string {
	if m.Label != "" {
		return m.Label
	}
	return m.Key
}

func formatMetric(m info.Metric) string {
	f, ok := info.Number(m.Value)
	if !ok {
		return fmt.Sprint(m.Value)
	}
	switch m.Unit {
	case "percent":
		return num(f) + "%"
	case "bytes":
		return humanBytes(f)
	case "bytes_per_second":
		return humanRate(f)
	case "celsius":
		return num(f) + " °C"
	case "seconds":
		return shortDuration(time.Duration(f * float64(time.Second)))
	case "hertz":
		return num(f) + " Hz"
	case "ratio":
		return fmt.Sprintf("%.0f%%", f*100)
	case "count":
		return fmt.Sprintf("%.0f", f)
	}
	return num(f)
}

func formatState(v any) string {
	if b, ok := v.(bool); ok {
		if b {
			return "yes"
		}
		return "no"
	}
	return fmt.Sprint(v)
}

func num(f float64) string {
	a := math.Abs(f)
	switch {
	case a >= 100:
		return fmt.Sprintf("%.0f", f)
	case a >= 10:
		return fmt.Sprintf("%.1f", f)
	default:
		return fmt.Sprintf("%.2f", f)
	}
}

func humanBytes(f float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for math.Abs(f) >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

func humanRate(f float64) string {
	units := []string{"B", "K", "M", "G", "T"}
	i := 0
	for math.Abs(f) >= 1000 && i < len(units)-1 {
		f /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f%s/s", f, units[i])
	}
	return fmt.Sprintf("%.1f%s/s", f, units[i])
}

func shortDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return fmt.Sprintf("%ds", int(d/time.Second))
}

func primaryKey(kind string) string {
	switch kind {
	case "diy-sdwan":
		return "rx.bytes_per_second"
	case "diy-key", "diy-port":
		return "npu.percent"
	}
	return ""
}

func history(samples []map[string]float64, key string) []float64 {
	if key == "" {
		return nil
	}
	out := make([]float64, 0, len(samples))
	for _, s := range samples {
		if v, ok := s[key]; ok {
			out = append(out, v)
		}
	}
	return out
}

func spark(points []float64) (string, string) {
	const w, h, pad = 300.0, 42.0, 3.0
	if len(points) == 0 {
		return "", ""
	}
	if len(points) == 1 {
		points = []float64{points[0], points[0]}
	}
	min, max := points[0], points[0]
	for _, v := range points {
		if v < min {
			min = v
		}
		if v > max {
			max = v
		}
	}
	if max == min {
		max = min + 1
	}
	x := func(i int) float64 {
		return pad + float64(i)*(w-2*pad)/float64(len(points)-1)
	}
	y := func(v float64) float64 {
		return h - pad - (v-min)/(max-min)*(h-2*pad)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "M%.1f %.1f", x(0), y(points[0]))
	for i := 1; i < len(points); i++ {
		fmt.Fprintf(&b, "L%.1f %.1f", x(i), y(points[i]))
	}
	line := b.String()
	area := fmt.Sprintf("%sL%.1f %.1fL%.1f %.1fZ", line, x(len(points)-1), h-pad, x(0), h-pad)
	return line, area
}
