package web

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const activityLimit = 500

type activityView struct {
	Time          string
	Category      string
	CategoryClass string
	ProjectID     string
	ProjectName   string
	Summary       string
	Detail        string
	Actor         string
	ProjectExists bool
}

type activityFilter struct {
	Name  string
	Label string
	Count int
}

type activityData struct {
	baseData
	Activities []activityView
	Filters    []activityFilter
	Selected   string
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	selected := r.URL.Query().Get("category")
	switch selected {
	case "all", "control", "access", "connectivity", "security":
	default:
		// Alert events are not part of Activity any more; an old bookmark to
		// ?category=alerts falls back to the full operator log.
		selected = "all"
	}
	projects := s.cfg.Store.Snapshot()
	s.syncAlerts(projects)
	names := make(map[string]string, len(projects))
	hidden := make(map[string]bool)
	for _, p := range projects {
		if s.integrationDisabled(projectKind(p)) {
			// Activity for a masked deployment would reveal it again.
			hidden[p.ID] = true
			continue
		}
		names[p.ID] = p.Name
	}
	items, err := readActivity(s.cfg.AuditPath, names, activityLimit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if len(hidden) > 0 {
		visible := items[:0]
		for _, a := range items {
			if !hidden[a.ProjectID] {
				visible = append(visible, a)
			}
		}
		items = visible
	}
	if !s.isAdmin(r) {
		allowed := make(map[string]bool)
		for _, p := range s.accessibleProjects(r, projects) {
			allowed[p.ID] = true
		}
		visible := items[:0]
		for _, a := range items {
			if a.ProjectID != "" && allowed[a.ProjectID] {
				visible = append(visible, a)
			}
		}
		items = visible
	}
	// Alerts own their lifecycle entries. Keep them in the audit file, but do
	// not repeat them here beside the Alerts page and nav count.
	visible := items[:0]
	for _, a := range items {
		if a.Category == "alerts" {
			continue
		}
		visible = append(visible, a)
	}
	items = visible
	for i := range items {
		if items[i].ProjectID != "" {
			_, items[i].ProjectExists = s.cfg.Store.Get(items[i].ProjectID)
		}
	}
	counts := map[string]int{"all": len(items)}
	for _, a := range items {
		counts[a.Category]++
	}
	filters := []activityFilter{
		{Name: "all", Label: "All", Count: counts["all"]},
		{Name: "control", Label: "Control", Count: counts["control"]},
		{Name: "access", Label: "Access", Count: counts["access"]},
		{Name: "connectivity", Label: "Connectivity", Count: counts["connectivity"]},
		{Name: "security", Label: "Security", Count: counts["security"]},
	}
	if selected != "all" {
		filtered := items[:0]
		for _, a := range items {
			if a.Category == selected {
				filtered = append(filtered, a)
			}
		}
		items = filtered
	}
	s.render(w, "activity", activityData{
		baseData:   s.newBase(w, r, "Activity", "Operator and platform events.", "activity"),
		Activities: items,
		Filters:    filters,
		Selected:   selected,
	})
}

func readActivity(path string, names map[string]string, limit int) ([]activityView, error) {
	if path == "" {
		return nil, nil
	}
	paths := []string{path}
	for i := 1; i <= 5; i++ {
		paths = append(paths, path+"."+strconv.Itoa(i))
	}
	var out []activityView
	for _, candidate := range paths {
		items, err := readActivityFile(candidate, names, limit)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func readActivityFile(path string, names map[string]string, limit int) ([]activityView, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return nil, err
	}
	// Read a bounded tail; the audit file is append-only and can be large.
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	const tail = 2 << 20
	start := info.Size() - tail
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	out := make([]activityView, 0, limit)
	scanned := 0
	for scanner.Scan() {
		scanned++
		if scanned > 20000 {
			break
		}
		var raw map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &raw); err != nil {
			continue
		}
		if item, ok := activityFromEvent(raw, names); ok {
			out = append(out, item)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func activityFromEvent(raw map[string]any, names map[string]string) (activityView, bool) {
	event := stringField(raw, "event")
	projectID := stringField(raw, "project_id")
	projectName := names[projectID]
	if projectName == "" {
		projectName = stringField(raw, "name")
	}
	if projectName == "" {
		projectName = projectID
	}
	ts, _ := time.Parse(time.RFC3339Nano, stringField(raw, "ts"))
	item := activityView{
		Time:        ts.Local().Format("2006-01-02 15:04:05"),
		ProjectID:   projectID,
		ProjectName: projectName,
		Actor:       stringField(raw, "requested_by"),
	}
	if item.Actor == "" {
		item.Actor = stringField(raw, "actor")
	}
	if item.Actor == "" {
		item.Actor = stringField(raw, "remote")
	}
	switch event {
	case "project_created":
		item.Category, item.Summary = "access", "Deployment created"
		item.Detail = strings.TrimSpace("Kind " + stringField(raw, "kind"))
	case "project_deleted":
		item.Category, item.Summary = "access", "Deployment deleted"
	case "key_created":
		item.Category, item.Summary = "access", "Key issued"
		item.Detail = joinDetail(stringField(raw, "name"), stringField(raw, "key_id"), strings.Join(stringSlice(raw, "scopes"), ", "))
	case "key_revoked":
		item.Category, item.Summary = "access", "Key revoked"
		item.Detail = stringField(raw, "key_id")
	case "key_deleted":
		item.Category, item.Summary = "access", "Revoked key deleted"
		item.Detail = stringField(raw, "key_id")
	case "key_rotated":
		item.Category, item.Summary = "access", "Key rotated"
		item.Detail = joinDetail(stringField(raw, "old_key_id"), stringField(raw, "new_key_id"))
	case "key_renewed":
		item.Category, item.Summary = "access", "Key renewed"
		item.Detail = stringField(raw, "key_id")
	case "protect_key_set":
		item.Category, item.Summary = "security", "Protect API key configured"
	case "protect_key_cleared":
		item.Category, item.Summary = "security", "Protect API key cleared"
	case "command_created":
		item.Category, item.Summary = "control", "Command queued: "+stringField(raw, "action")
		item.Detail = stringField(raw, "command_id")
	case "command_delivered":
		item.Category, item.Summary = "control", "Command delivered: "+stringField(raw, "action")
		item.Detail = stringField(raw, "command_id")
	case "command_result":
		item.Category = "control"
		item.Summary = "Command " + stringField(raw, "status") + ": " + stringField(raw, "action")
		item.Detail = stringField(raw, "command_id")
	case "command_cancelled":
		item.Category, item.Summary = "control", "Command cancelled: "+stringField(raw, "action")
		item.Detail = stringField(raw, "command_id")
	case "command_result_revealed":
		item.Category, item.Summary = "control", "Secret result revealed: "+stringField(raw, "action")
		item.Detail = stringField(raw, "command_id")
	case "alert_opened":
		item.Category, item.Summary = "alerts", "Alert opened: "+stringField(raw, "title")
		item.Detail = stringField(raw, "severity")
	case "alert_dismissed":
		item.Category, item.Summary = "alerts", "Alert dismissed: "+stringField(raw, "title")
		item.Detail = stringField(raw, "alert_id")
	case "alert_resolved":
		item.Category, item.Summary = "alerts", "Alert resolved: "+stringField(raw, "title")
		item.Detail = stringField(raw, "alert_id")
	case "report_unauthorized":
		item.Category, item.Summary = "connectivity", "Report key rejected"
		item.Detail = stringField(raw, "key_id")
	case "command_unauthorized":
		item.Category, item.Summary = "connectivity", "Control key rejected"
		item.Detail = stringField(raw, "key_id")
	case "local_password_changed":
		item.Category, item.Summary = "security", "Local password changed"
	case "local_password_reset":
		item.Category, item.Summary = "security", "Local password reset requested"
	case "oidc_settings_saved":
		item.Category, item.Summary = "security", "OIDC settings saved"
	case "local_login_disabled":
		item.Category, item.Summary = "security", "Local login disabled"
	case "local_login_enabled":
		item.Category, item.Summary = "security", "Local login enabled"
	case "admin_setup":
		item.Category, item.Summary = "security", "Local administrator created"
	case "admin_login":
		item.Category, item.Summary = "security", "Administrator signed in"
	case "admin_login_failed":
		item.Category, item.Summary = "security", "Local login failed"
	default:
		return activityView{}, false
	}
	if item.Category == "" {
		item.Category = "system"
	}
	item.CategoryClass = item.Category
	return item, true
}

func stringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func stringSlice(m map[string]any, key string) []string {
	raw, ok := m[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func joinDetail(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}
