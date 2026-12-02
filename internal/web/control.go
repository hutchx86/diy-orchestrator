package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/apikey"
	"github.com/hutchx86/diy-orchestrator/internal/control"
	"github.com/hutchx86/diy-orchestrator/internal/oidcauth"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

var (
	errNoCapabilities    = errors.New("the agent has not advertised control capabilities")
	errUnsupportedAction = errors.New("the agent does not advertise this action")
)

func (s *Server) handleCommandNext(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeUnauthorized(w)
		return
	}
	now := s.now()
	project, key, err := s.cfg.Store.Authenticate(token, now, apikey.ScopeControl)
	if err != nil {
		id, _, _ := apikey.Parse(token)
		s.cfg.Store.Audit("command_unauthorized", map[string]any{
			"remote": remoteHost(r), "key_id": id,
		})
		writeUnauthorized(w)
		return
	}
	s.cfg.Store.MaybeRenewExpiry(project.ID, key.ID, now)
	cmd, ok := s.cfg.Control.Next(project.ID)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"command": cmd})
}

type commandResultRequest struct {
	Status string         `json:"status"`
	Result map[string]any `json:"result"`
	Error  string         `json:"error"`
}

func (s *Server) handleCommandResult(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeUnauthorized(w)
		return
	}
	now := s.now()
	project, key, err := s.cfg.Store.Authenticate(token, now, apikey.ScopeControl)
	if err != nil {
		writeUnauthorized(w)
		return
	}
	s.cfg.Store.MaybeRenewExpiry(project.ID, key.ID, now)
	var req commandResultRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	cmd, err := s.cfg.Control.Result(project.ID, r.PathValue("id"), req.Status, req.Result, req.Error)
	if err != nil {
		writeControlError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"command": cmd})
}

func (s *Server) handleListCommands(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"schema":   "diy.orchestrator.commands/v1",
		"commands": s.cfg.Control.List(project.ID, 50),
	})
}

type createCommandRequest struct {
	Action  string         `json:"action"`
	Params  map[string]any `json:"params"`
	Confirm bool           `json:"confirm"`
}

func (s *Server) handleCreateCommand(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	kind := projectKind(project)
	if kind == "" {
		writeJSONError(w, http.StatusConflict, "no_kind", "the project has not reported a kind yet")
		return
	}
	var req createCommandRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.checkAction(project, req.Action); err != nil {
		writeJSONError(w, http.StatusConflict, "unsupported_action", err.Error())
		return
	}
	cmd, err := s.cfg.Control.Submit(project.ID, kind, req.Action, req.Params, req.Confirm, requestedBy(r))
	if err != nil {
		writeControlError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"command": cmd})
}

func (s *Server) handleCancelCommand(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	cmd, err := s.cfg.Control.Cancel(project.ID, r.PathValue("cmdID"))
	if err != nil {
		writeControlError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"command": cmd})
}

type projectPage struct {
	baseData
	Project      store.ProjectView
	Kind         string
	KindClass    string
	Endpoint     string
	LastReport   string
	Capabilities []string
	HasCaps      bool
	EntityLabel  string
	EntityCount  int
	ControlKeys  int
	Groups       []actionGroup
	Commands     []commandView
	Notice       string
	Error        string
}

type actionGroup struct {
	Name    string
	Actions []actionView
}

type actionPage struct {
	baseData
	Project store.ProjectView
	Action  actionView
	Error   string
}

type actionView struct {
	Name        string
	Label       string
	Description string
	Destructive bool
	Blocked     string
	Fields      []control.Field
}

type commandView struct {
	ID          string
	Action      string
	Status      string
	StatusClass string
	Created     string
	Completed   string
	Error       string
	Params      string
	Result      string
	CanCancel   bool
}

func (s *Server) handleProject(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	notice := ""
	if q := r.URL.Query().Get("queued"); q != "" {
		notice = "Command queued: " + q
	}
	s.render(w, "project", s.projectPageData(w, r, project, notice, ""))
}

func (s *Server) handleActionPage(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	action, ok := control.Find(projectKind(project), r.PathValue("action"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.checkAction(project, action.Name); err != nil {
		s.render(w, "project", s.projectPageData(w, r, project, "", err.Error()))
		return
	}
	av := actionView{
		Name:        action.Name,
		Label:       action.Label,
		Description: action.Description,
		Destructive: action.Destructive,
		Fields:      action.Fields,
	}
	if action.Name == "instance.rename" {
		if n := cameraCount(project); n > 0 {
			av.Blocked = fmt.Sprintf("%d camera(s) are paired. Unpair every camera before renaming.", n)
		}
	}
	snapshot := s.cfg.Store.Snapshot()
	_, _, _, alerts := s.buildDevices(snapshot)
	base := s.newBase(w, r, "Project control", project.Name, "projects")
	base.DevicesCount = len(snapshot)
	base.AlertCount = alerts
	s.render(w, "action", actionPage{baseData: base, Project: project, Action: av})
}

func (s *Server) projectPageData(w http.ResponseWriter, r *http.Request, project store.ProjectView, notice, errMsg string) projectPage {
	snapshot := s.cfg.Store.Snapshot()
	_, _, _, alerts := s.buildDevices(snapshot)
	base := s.newBase(w, r, "Project control", project.Name, "projects")
	base.DevicesCount = len(snapshot)
	base.AlertCount = alerts

	kind := projectKind(project)
	caps := capabilities(project)
	allowed := make(map[string]bool, len(caps))
	for _, c := range caps {
		allowed[c] = true
	}
	cameras := cameraCount(project)
	entityLabel, entityCount := projectEntityMeta(kind, project)

	groupOrder := make([]string, 0)
	grouped := make(map[string][]actionView)
	for _, a := range control.Actions(kind) {
		if !allowed[a.Name] {
			continue
		}
		av := actionView{
			Name:        a.Name,
			Label:       a.Label,
			Description: a.Description,
			Destructive: a.Destructive,
			Fields:      a.Fields,
		}
		if a.Name == "instance.rename" && cameras > 0 {
			av.Blocked = fmt.Sprintf("%d camera(s) are paired. Unpair every camera before renaming.", cameras)
		}
		group := a.Group
		if group == "" {
			group = "Actions"
		}
		if _, ok := grouped[group]; !ok {
			groupOrder = append(groupOrder, group)
		}
		grouped[group] = append(grouped[group], av)
	}
	groups := make([]actionGroup, 0, len(groupOrder))
	for _, name := range groupOrder {
		groups = append(groups, actionGroup{Name: name, Actions: grouped[name]})
	}

	commands := make([]commandView, 0)
	for _, c := range s.cfg.Control.List(project.ID, 50) {
		commands = append(commands, commandView{
			ID:          c.ID,
			Action:      c.Action,
			Status:      string(c.Status),
			StatusClass: commandStatusClass(c.Status),
			Created:     c.CreatedAt.Format("2006-01-02 15:04:05"),
			Completed:   formatOptionalTime(c.CompletedAt),
			Error:       c.Error,
			Params:      jsonText(c.Params),
			Result:      jsonText(c.Result),
			CanCancel:   c.Status == control.StatusPending,
		})
	}

	last := "never"
	if project.LastReportAt != nil {
		last = shortDuration(s.now().Sub(*project.LastReportAt)) + " ago"
	}

	return projectPage{
		baseData:     base,
		Project:      project,
		Kind:         kind,
		KindClass:    kindClass(kind),
		Endpoint:     s.reportEndpoint(r),
		LastReport:   last,
		Capabilities: caps,
		HasCaps:      len(caps) > 0,
		EntityLabel:  entityLabel,
		EntityCount:  entityCount,
		ControlKeys:  activeControlKeys(project, s.now()),
		Groups:       groups,
		Commands:     commands,
		Notice:       notice,
		Error:        errMsg,
	}
}

func (s *Server) handleCreateCommandForm(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	kind := projectKind(project)
	if kind == "" {
		s.render(w, "project", s.projectPageData(w, r, project, "", "The project has not reported a kind yet."))
		return
	}
	if err := r.ParseForm(); err != nil {
		s.render(w, "project", s.projectPageData(w, r, project, "", "Could not read the form."))
		return
	}
	action, ok := control.Find(kind, r.PostFormValue("action"))
	if !ok {
		s.render(w, "project", s.projectPageData(w, r, project, "", "Unknown action."))
		return
	}
	if err := s.checkAction(project, action.Name); err != nil {
		s.render(w, "project", s.projectPageData(w, r, project, "", err.Error()))
		return
	}
	params := make(map[string]any, len(action.Fields))
	for _, f := range action.Fields {
		key := "param_" + f.Name
		if f.Type == "bool" {
			params[f.Name] = r.PostFormValue(key) != ""
			continue
		}
		if v := strings.TrimSpace(r.PostFormValue(key)); v != "" {
			params[f.Name] = v
		}
	}
	confirm := r.PostFormValue("confirm") != ""
	if _, err := s.cfg.Control.Submit(project.ID, kind, action.Name, params, confirm, requestedBy(r)); err != nil {
		s.render(w, "project", s.projectPageData(w, r, project, "", controlFormError(err)))
		return
	}
	http.Redirect(w, r, "/projects/"+project.ID+"?queued="+url.QueryEscape(action.Name), http.StatusSeeOther)
}

func (s *Server) handleCancelCommandForm(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.Store.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := s.cfg.Control.Cancel(project.ID, r.PathValue("cmdID")); err != nil {
		s.render(w, "project", s.projectPageData(w, r, project, "", controlFormError(err)))
		return
	}
	http.Redirect(w, r, "/projects/"+project.ID, http.StatusSeeOther)
}

func (s *Server) checkAction(project store.ProjectView, action string) error {
	caps := capabilities(project)
	if len(caps) == 0 {
		return errNoCapabilities
	}
	for _, c := range caps {
		if c == action {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", errUnsupportedAction, action)
}

func projectKind(p store.ProjectView) string {
	if p.Kind != "" {
		return strings.ToLower(p.Kind)
	}
	if p.Report != nil {
		return strings.ToLower(p.Report.Kind)
	}
	return ""
}

func capabilities(p store.ProjectView) []string {
	if p.Report == nil {
		return nil
	}
	return p.Report.Capabilities
}

func cameraCount(p store.ProjectView) int {
	return countEntities(p, "camera")
}

func countEntities(p store.ProjectView, kind string) int {
	if p.Report == nil {
		return 0
	}
	n := 0
	for _, e := range p.Report.Entities {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// projectEntityMeta names the sub-entities that matter for the kind. A camera
// count is meaningful only for diy-port.
func projectEntityMeta(kind string, p store.ProjectView) (string, int) {
	if p.Report == nil {
		return "Entities", 0
	}
	switch strings.ToLower(kind) {
	case "diy-port":
		return "Paired cameras", countEntities(p, "camera")
	case "diy-sdwan":
		return "Sites", countEntities(p, "site")
	case "diy-key":
		return "Work items", len(p.Report.Entities)
	}
	return "Entities", len(p.Report.Entities)
}

func activeControlKeys(p store.ProjectView, now time.Time) int {
	n := 0
	for _, k := range p.Keys {
		if k.RevokedAt != nil {
			continue
		}
		if k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) {
			continue
		}
		for _, scope := range k.Scopes {
			if scope == apikey.ScopeControl {
				n++
				break
			}
		}
	}
	return n
}

func requestedBy(r *http.Request) string {
	if sess, ok := oidcauth.SessionFromContext(r.Context()); ok {
		if sess.Email != "" {
			return sess.Email
		}
		return sess.Subject
	}
	return "dev"
}

func commandStatusClass(s control.Status) string {
	switch s {
	case control.StatusSucceeded:
		return "ok"
	case control.StatusFailed, control.StatusExpired:
		return "bad"
	case control.StatusPending, control.StatusDelivered:
		return "warn"
	}
	return "muted"
}

func formatOptionalTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("15:04:05")
}

func jsonText(v any) string {
	if v == nil {
		return ""
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	const max = 12000
	if len(b) > max {
		return string(b[:max]) + "\n... (truncated)"
	}
	return string(b)
}

func writeControlError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, control.ErrInvalidAction):
		writeJSONError(w, http.StatusBadRequest, "unknown_action", err.Error())
	case errors.Is(err, control.ErrInvalidParams):
		writeJSONError(w, http.StatusBadRequest, "invalid_params", err.Error())
	case errors.Is(err, control.ErrConfirmation):
		writeJSONError(w, http.StatusBadRequest, "confirmation_required", "destructive actions require confirm:true")
	case errors.Is(err, control.ErrQueueFull):
		writeJSONError(w, http.StatusTooManyRequests, "queue_full", "the project command queue is full")
	case errors.Is(err, control.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "not_found", "command not found")
	case errors.Is(err, control.ErrNotDelivered):
		writeJSONError(w, http.StatusConflict, "not_delivered", "the command has not been delivered")
	case errors.Is(err, control.ErrInFlight):
		writeJSONError(w, http.StatusConflict, "in_flight", "the command is already in flight")
	case errors.Is(err, control.ErrInvalidStatus):
		writeJSONError(w, http.StatusBadRequest, "invalid_status", "status must be succeeded or failed")
	default:
		writeJSONError(w, http.StatusInternalServerError, "internal", "control operation failed")
	}
}

func controlFormError(err error) string {
	switch {
	case errors.Is(err, control.ErrConfirmation):
		return "Tick the confirmation box for a destructive action."
	case errors.Is(err, control.ErrInvalidAction):
		return "That action is not available for this kind."
	case errors.Is(err, control.ErrInvalidParams):
		return "Check the fields: " + err.Error()
	case errors.Is(err, control.ErrQueueFull):
		return "The queue is full. Wait for the pending commands to finish."
	case errors.Is(err, errNoCapabilities):
		return "The agent has not advertised control capabilities. Update it and let it report first."
	case errors.Is(err, errUnsupportedAction):
		return "The agent does not advertise this action."
	default:
		return "The command could not be queued. Check the daemon log."
	}
}
