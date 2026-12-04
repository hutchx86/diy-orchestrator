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
	Gaps        []sparkGap
	GapLabel    string
	Outage      *outageView
	Stale       bool
	Error       string
	LastReport  string
	Alert       bool
}

type seriesPoint struct {
	At    time.Time
	Value float64
}

type sparkGap struct {
	X     float64
	Width float64
}

type outageView struct {
	Start     string
	End       string
	Duration  string
	Failures  int
	LastError string
	Restarted bool
}

func toOutageView(o *info.Outage, now time.Time) *outageView {
	if o == nil {
		return nil
	}
	end := o.End
	if end.IsZero() {
		end = now
	}
	return &outageView{
		Start:     o.Start.Format("2006-01-02 15:04:05"),
		End:       end.Format("2006-01-02 15:04:05"),
		Duration:  shortDuration(end.Sub(o.Start)),
		Failures:  o.Failures,
		LastError: o.LastError,
		Restarted: o.Restarted,
	}
}

func (s *Server) activeOutageView(p store.ProjectView, now time.Time) *outageView {
	if p.LastOutage == nil {
		return nil
	}
	if s.cfg.Alerts != nil {
		key := "outage:" + p.LastOutage.Start.UTC().Format(time.RFC3339Nano)
		if !s.cfg.Alerts.Active(alertID(p.ID, key)) {
			return nil
		}
	}
	return toOutageView(p.LastOutage, now)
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
	if s.cfg.Alerts != nil {
		s.syncAlerts(projects)
	}
	devices := make([]deviceView, 0, len(projects))
	healthy, degraded, alerts := 0, 0, 0
	for _, p := range projects {
		if isHostProject(p) {
			continue
		}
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
	if s.cfg.Alerts != nil {
		alerts = s.cfg.Alerts.CountActive()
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
		Outage:      s.activeOutageView(p, now),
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
	points := series(p.History, p.HistoryTimes, primaryKey(d.Kind))
	v.SparkLine, v.SparkArea, v.Gaps, v.GapLabel = spark(points)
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
	Name       string
	Kind       string
	LastReport string
	Stale      bool
	Keys       []keyRow
}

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
	rows := make([]deploymentRow, 0, len(projects))
	now := s.now()
	window := s.cfg.Store.KeyRenewWindow()
	for _, p := range projects {
		row := deploymentRow{ID: p.ID, Name: p.Name, Kind: p.Kind, LastReport: "never"}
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
		row.Keys = keyRows(p, now, window)
		rows = append(rows, row)
	}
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

func series(samples []map[string]float64, times []time.Time, key string) []seriesPoint {
	if key == "" {
		return nil
	}
	out := make([]seriesPoint, 0, len(samples))
	for i, s := range samples {
		v, ok := s[key]
		if !ok {
			continue
		}
		var at time.Time
		if i < len(times) {
			at = times[i]
		}
		out = append(out, seriesPoint{At: at, Value: v})
	}
	return out
}

func spark(points []seriesPoint) (string, string, []sparkGap, string) {
	const w, h, pad = 300.0, 42.0, 3.0
	if len(points) == 0 {
		return "", "", nil, ""
	}
	if len(points) == 1 {
		points = append(points, seriesPoint{At: points[0].At.Add(time.Second), Value: points[0].Value})
	}
	min, max := points[0].Value, points[0].Value
	for _, p := range points {
		if p.Value < min {
			min = p.Value
		}
		if p.Value > max {
			max = p.Value
		}
	}
	if max == min {
		max = min + 1
	}

	t0, t1 := points[0].At, points[len(points)-1].At
	timeAxis := !t0.IsZero() && t1.After(t0)
	x := func(i int) float64 {
		if timeAxis {
			return pad + float64(points[i].At.Sub(t0))/float64(t1.Sub(t0))*(w-2*pad)
		}
		return pad + float64(i)*(w-2*pad)/float64(len(points)-1)
	}
	y := func(v float64) float64 {
		return h - pad - (v-min)/(max-min)*(h-2*pad)
	}

	var gaps []sparkGap
	gapLabel := ""
	if timeAxis {
		deltas := make([]time.Duration, 0, len(points)-1)
		for i := 1; i < len(points); i++ {
			d := points[i].At.Sub(points[i-1].At)
			if d > 0 {
				deltas = append(deltas, d)
			}
		}
		if len(deltas) > 0 {
			sort.Slice(deltas, func(i, j int) bool { return deltas[i] < deltas[j] })
			// Use the lower quartile as the normal cadence: a long outage
			// can dominate the median when there are only a few samples.
			normal := deltas[len(deltas)/4]
			threshold := 3 * normal
			if threshold < 60*time.Second {
				threshold = 60 * time.Second
			}
			var widest time.Duration
			for i := 1; i < len(points); i++ {
				d := points[i].At.Sub(points[i-1].At)
				if d <= threshold {
					continue
				}
				gaps = append(gaps, sparkGap{X: x(i - 1), Width: x(i) - x(i-1)})
				if d > widest {
					widest = d
				}
			}
			if widest > 0 {
				gapLabel = shortDuration(widest)
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "M%.1f %.1f", x(0), y(points[0].Value))
	for i := 1; i < len(points); i++ {
		fmt.Fprintf(&b, "L%.1f %.1f", x(i), y(points[i].Value))
	}
	line := b.String()
	area := fmt.Sprintf("%sL%.1f %.1fL%.1f %.1fZ", line, x(len(points)-1), h-pad, x(0), h-pad)
	return line, area, gaps, gapLabel
}
