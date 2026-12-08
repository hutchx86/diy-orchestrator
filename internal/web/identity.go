package web

import (
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/hutchx86/diy-orchestrator/internal/authn"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type groupOption struct {
	ID      string
	Name    string
	Source  string
	Checked bool
	Synced  bool
}

type userOption struct {
	ID       string
	Username string
	Checked  bool
}

type groupChip struct {
	Name  string
	Class string
}

type userRow struct {
	authn.UserView
	GroupNames  string
	GroupChips  []groupChip
	IsSelf      bool
	Initials    string
	AvatarClass string
	StatusLabel string
	StatusClass string
	Href        string
	Selected    bool
}

type reachProject struct {
	Name      string
	Level     string
	CanDeploy bool
	Admin     bool
}

type userReach struct {
	Admin      bool
	Visible    int
	Editable   int
	Deployable int
	Projects   []reachProject
	More       int
}

type userDetail struct {
	Row          userRow
	GroupOptions []groupOption
	Reach        userReach
	IsSelf       bool
}

type userCounts struct {
	All      int
	Admins   int
	OIDC     int
	Disabled int
	Pending  int
}

type usersData struct {
	baseData
	Notice     string
	Error      string
	Users      []userRow
	Selected   *userDetail
	Query      string
	Filter     string
	Counts     userCounts
	CreateOpen bool
}

type groupRow struct {
	authn.Group
	MemberNames   string
	Members       []authn.UserView
	MemberOptions []userOption
}

type groupsData struct {
	baseData
	Notice string
	Error  string
	Groups []groupRow
	Users  []authn.UserView
}

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	users := s.cfg.Auth.Users()
	groups := s.cfg.Auth.Groups()
	groupNames := make(map[string]string, len(groups))
	for _, g := range groups {
		groupNames[g.ID] = g.Name
	}
	self, _ := s.principal(r)
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	filter := r.URL.Query().Get("filter")
	if filter == "" {
		filter = "all"
	}
	counts := userCounts{All: len(users)}
	for _, u := range users {
		if u.Admin {
			counts.Admins++
		}
		if u.Source == "oidc" {
			counts.OIDC++
		}
		if u.Disabled {
			counts.Disabled++
		}
		if u.MustChangePassword {
			counts.Pending++
		}
	}

	rows := make([]userRow, 0, len(users))
	for _, u := range users {
		row := s.userRow(u, groups, groupNames, self.User.ID, query, filter)
		if !userMatches(row.UserView, groups, query, filter) {
			continue
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		left := rows[i].Name
		if left == "" {
			left = rows[i].Username
		}
		right := rows[j].Name
		if right == "" {
			right = rows[j].Username
		}
		return strings.ToLower(left) < strings.ToLower(right)
	})

	selected := -1
	want := r.URL.Query().Get("user")
	for i := range rows {
		if rows[i].ID == want {
			selected = i
			break
		}
	}
	if selected < 0 && len(rows) > 0 {
		selected = 0
	}
	data := usersData{
		baseData:   s.newBase(w, r, "Users", "Local and Authentik accounts.", "users"),
		Notice:     r.URL.Query().Get("notice"),
		Error:      r.URL.Query().Get("error"),
		Users:      rows,
		Query:      query,
		Filter:     filter,
		Counts:     counts,
		CreateOpen: r.URL.Query().Get("new") != "",
	}
	if selected >= 0 {
		rows[selected].Selected = true
		data.Selected = &userDetail{
			Row:          rows[selected],
			GroupOptions: s.groupOptions(rows[selected].UserView, groups),
			Reach:        s.userReach(rows[selected].ID),
			IsSelf:       rows[selected].IsSelf,
		}
	}
	s.render(w, "users", data)
}

func (s *Server) userRow(u authn.UserView, groups []authn.Group, names map[string]string, selfID, query, filter string) userRow {
	row := userRow{
		UserView:    u,
		IsSelf:      selfID == u.ID,
		Initials:    userInitials(u),
		AvatarClass: avatarClass(u.ID),
		Href:        usersHref(u.ID, query, filter),
	}
	var chips []groupChip
	var labels []string
	for _, gid := range u.Groups {
		name := names[gid]
		if name == "" {
			continue
		}
		labels = append(labels, name)
		chips = append(chips, groupChip{Name: name, Class: groupClass(gid)})
	}
	row.GroupNames = strings.Join(labels, ", ")
	row.GroupChips = chips
	row.StatusLabel, row.StatusClass = userStatus(u)
	return row
}

func (s *Server) groupOptions(u authn.UserView, groups []authn.Group) []groupOption {
	options := make([]groupOption, 0, len(groups))
	for _, g := range groups {
		checked := false
		for _, gid := range u.Groups {
			if gid == g.ID {
				checked = true
				break
			}
		}
		options = append(options, groupOption{
			ID: g.ID, Name: g.Name, Source: g.Source,
			Checked: checked, Synced: g.Source == "oidc",
		})
	}
	return options
}

func userStatus(u authn.UserView) (string, string) {
	switch {
	case u.Disabled:
		return "Disabled", "bad"
	case u.MustChangePassword:
		return "Password pending", "warn"
	default:
		return "Active", "ok"
	}
}

func userInitials(u authn.UserView) string {
	name := strings.TrimSpace(u.Name)
	if name == "" {
		name = u.Username
	}
	parts := strings.Fields(name)
	if len(parts) >= 2 {
		return strings.ToUpper(firstRune(parts[0]) + firstRune(parts[1]))
	}
	if len(name) >= 2 {
		return strings.ToUpper(name[:2])
	}
	return strings.ToUpper(name)
}

func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return ""
}

func avatarClass(id string) string {
	var n uint32
	for i := 0; i < len(id); i++ {
		n = n*31 + uint32(id[i])
	}
	return "av-" + string(rune('1'+n%6))
}

func groupClass(id string) string {
	var n uint32
	for i := 0; i < len(id); i++ {
		n = n*31 + uint32(id[i])
	}
	return "g" + string(rune('0'+n%6))
}

func usersHref(id, query, filter string) string {
	v := url.Values{"user": {id}}
	if query != "" {
		v.Set("q", query)
	}
	if filter != "" && filter != "all" {
		v.Set("filter", filter)
	}
	return "/users?" + v.Encode()
}

func userMatches(u authn.UserView, groups []authn.Group, query, filter string) bool {
	switch filter {
	case "admins":
		if !u.Admin {
			return false
		}
	case "local":
		if u.Source == "oidc" {
			return false
		}
	case "oidc":
		if u.Source != "oidc" {
			return false
		}
	case "disabled":
		if !u.Disabled {
			return false
		}
	case "pending":
		if !u.MustChangePassword {
			return false
		}
	}
	if query == "" {
		return true
	}
	q := strings.ToLower(query)
	if strings.Contains(strings.ToLower(u.Username), q) ||
		strings.Contains(strings.ToLower(u.Name), q) ||
		strings.Contains(strings.ToLower(u.Email), q) {
		return true
	}
	for _, g := range groups {
		for _, gid := range u.Groups {
			if gid == g.ID && strings.Contains(strings.ToLower(g.Name), q) {
				return true
			}
		}
	}
	return false
}

func (s *Server) userReach(userID string) userReach {
	if s.cfg.Auth == nil {
		return userReach{}
	}
	p, ok := s.cfg.Auth.Principal(userID)
	if !ok {
		return userReach{}
	}
	projects := s.visibleDeploymentProjects(s.cfg.Store.Snapshot())
	reach := userReach{Admin: p.Admin}
	for _, project := range projects {
		level, canDeploy := projectGrant(project, p)
		if accessRank(level) == 0 {
			continue
		}
		reach.Visible++
		if accessRank(level) >= accessRank(store.AccessEdit) {
			reach.Editable++
		}
		if canDeploy {
			reach.Deployable++
		}
		shown := level
		if p.Admin {
			shown = "admin"
		}
		reach.Projects = append(reach.Projects, reachProject{
			Name: project.Name, Level: shown, CanDeploy: canDeploy, Admin: p.Admin,
		})
	}
	sort.SliceStable(reach.Projects, func(i, j int) bool {
		return strings.ToLower(reach.Projects[i].Name) < strings.ToLower(reach.Projects[j].Name)
	})
	if len(reach.Projects) > 6 {
		reach.More = len(reach.Projects) - 6
		reach.Projects = reach.Projects[:6]
	}
	return reach
}

func identityNotice(w http.ResponseWriter, r *http.Request, page, msg string) {
	redirectWith(w, r, page, "notice", msg)
}

func identityError(w http.ResponseWriter, r *http.Request, page, msg string) {
	redirectWith(w, r, page, "error", msg)
}

func redirectWith(w http.ResponseWriter, r *http.Request, page, key, msg string) {
	u, err := url.Parse(page)
	if err != nil {
		http.Redirect(w, r, page, http.StatusSeeOther)
		return
	}
	q := u.Query()
	q.Set(key, msg)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	user, err := s.cfg.Auth.CreateUser(
		r.PostFormValue("username"), r.PostFormValue("name"), r.PostFormValue("email"),
		r.PostFormValue("password"), r.PostFormValue("admin") != "", true,
	)
	if err != nil {
		identityError(w, r, "/users?new=1", err.Error())
		return
	}
	s.cfg.Store.Audit("user_created", map[string]any{"actor": requestActor(r), "user_id": user.ID, "username": user.Username})
	identityNotice(w, r, "/users?user="+url.QueryEscape(user.ID), "User "+user.Username+" created. They must change the temporary password at first sign-in.")
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	disabled := r.PostFormValue("disabled") != ""
	if r.PostFormValue("account_toggle") == "1" {
		disabled = r.PostFormValue("account_enabled") == ""
	}
	if p, ok := s.principal(r); ok && id == p.User.ID && disabled {
		identityError(w, r, "/users?user="+url.QueryEscape(id), "You cannot disable your own account.")
		return
	}
	if err := s.cfg.Auth.UpdateUser(id, r.PostFormValue("name"), r.PostFormValue("email"),
		r.PostFormValue("admin") != "", disabled); err != nil {
		identityError(w, r, "/users", err.Error())
		return
	}
	s.cfg.Store.Audit("user_updated", map[string]any{"actor": requestActor(r), "user_id": id})
	identityNotice(w, r, "/users?user="+url.QueryEscape(id), "User updated.")
}

func (s *Server) handleResetUserPassword(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if err := s.cfg.Auth.ResetUserPassword(id, r.PostFormValue("password"), true); err != nil {
		identityError(w, r, "/users", err.Error())
		return
	}
	s.cfg.Store.Audit("user_password_reset", map[string]any{"actor": requestActor(r), "user_id": id})
	identityNotice(w, r, "/users?user="+url.QueryEscape(id), "Temporary password set. The user must change it at next sign-in.")
}

func (s *Server) handleUserGroups(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	user, ok := s.cfg.Auth.User(id)
	if !ok {
		identityError(w, r, "/users", "User not found.")
		return
	}
	desired := make(map[string]bool)
	for _, gid := range r.PostForm["groups"] {
		desired[gid] = true
	}
	// OIDC group membership is owned by the provider. Preserve whatever the
	// last login synced, regardless of what the form posted.
	for _, g := range s.cfg.Auth.Groups() {
		if g.Source != "oidc" {
			continue
		}
		if hasString(user.Groups, g.ID) {
			desired[g.ID] = true
		} else {
			delete(desired, g.ID)
		}
	}
	groups := make([]string, 0, len(desired))
	for gid := range desired {
		groups = append(groups, gid)
	}
	if err := s.cfg.Auth.SetUserGroups(id, groups); err != nil {
		identityError(w, r, "/users?user="+url.QueryEscape(id), err.Error())
		return
	}
	s.cfg.Store.Audit("user_groups_changed", map[string]any{"actor": requestActor(r), "user_id": id})
	identityNotice(w, r, "/users?user="+url.QueryEscape(id), "Group membership updated.")
}

func hasString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if p, ok := s.principal(r); ok && id == p.User.ID {
		identityError(w, r, "/users?user="+url.QueryEscape(id), "You cannot delete your own account.")
		return
	}
	if err := s.cfg.Auth.DeleteUser(id); err != nil {
		identityError(w, r, "/users", err.Error())
		return
	}
	s.cleanAccessSubject(r, func(g store.AccessGrant) bool { return g.UserID == id })
	s.cfg.Store.Audit("user_deleted", map[string]any{"actor": requestActor(r), "user_id": id})
	identityNotice(w, r, "/users", "User deleted. Project grants for that user were removed.")
}

func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	users := s.cfg.Auth.Users()
	data := groupsData{
		baseData: s.newBase(w, r, "Groups", "Project access groups, local and Authentik-managed.", "groups"),
		Notice:   r.URL.Query().Get("notice"),
		Error:    r.URL.Query().Get("error"),
		Users:    users,
	}
	for _, g := range s.cfg.Auth.Groups() {
		row := groupRow{Group: g}
		var names []string
		for _, u := range users {
			checked := false
			for _, gid := range u.Groups {
				if gid == g.ID {
					checked = true
					break
				}
			}
			row.MemberOptions = append(row.MemberOptions, userOption{ID: u.ID, Username: u.Username, Checked: checked})
			if checked {
				row.Members = append(row.Members, u)
				names = append(names, u.Username)
			}
		}
		row.MemberNames = strings.Join(names, ", ")
		data.Groups = append(data.Groups, row)
	}
	s.render(w, "groups", data)
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	g, err := s.cfg.Auth.CreateGroup(r.PostFormValue("name"), r.PostFormValue("admin") != "")
	if err != nil {
		identityError(w, r, "/groups", err.Error())
		return
	}
	s.cfg.Store.Audit("group_created", map[string]any{"actor": requestActor(r), "group_id": g.ID, "name": g.Name})
	identityNotice(w, r, "/groups", "Group "+g.Name+" created.")
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if err := s.cfg.Auth.UpdateGroup(id, r.PostFormValue("name"), r.PostFormValue("admin") != ""); err != nil {
		identityError(w, r, "/groups", err.Error())
		return
	}
	s.cfg.Store.Audit("group_updated", map[string]any{"actor": requestActor(r), "group_id": id})
	identityNotice(w, r, "/groups", "Group updated.")
}

func (s *Server) handleGroupMembers(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if err := s.cfg.Auth.SetGroupMembers(id, r.PostForm["users"]); err != nil {
		identityError(w, r, "/groups", err.Error())
		return
	}
	s.cfg.Store.Audit("group_members_changed", map[string]any{"actor": requestActor(r), "group_id": id})
	identityNotice(w, r, "/groups", "Group members updated.")
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if err := s.cfg.Auth.DeleteGroup(id); err != nil {
		identityError(w, r, "/groups", err.Error())
		return
	}
	s.cleanAccessSubject(r, func(g store.AccessGrant) bool { return g.GroupID == id })
	s.cfg.Store.Audit("group_deleted", map[string]any{"actor": requestActor(r), "group_id": id})
	identityNotice(w, r, "/groups", "Group deleted. Project grants for that group were removed.")
}

// cleanAccessSubject rewrites every project that still references a deleted
// user or group.
func (s *Server) cleanAccessSubject(r *http.Request, match func(store.AccessGrant) bool) {
	for _, project := range s.cfg.Store.Snapshot() {
		kept := make([]store.AccessGrant, 0, len(project.Access))
		changed := false
		for _, grant := range project.Access {
			if match(grant) {
				changed = true
				continue
			}
			kept = append(kept, grant)
		}
		if changed {
			_ = s.cfg.Store.SetProjectAccess(project.ID, kept)
		}
	}
}

type accessRow struct {
	Subject   string
	Name      string
	Type      string
	Level     string
	CanDeploy bool
}

func (s *Server) accessRows(project store.ProjectView) []accessRow {
	groupNames := make(map[string]string)
	if s.cfg.Auth != nil {
		for _, g := range s.cfg.Auth.Groups() {
			groupNames[g.ID] = g.Name
		}
	}
	userNames := make(map[string]string)
	if s.cfg.Auth != nil {
		for _, u := range s.cfg.Auth.Users() {
			userNames[u.ID] = u.Username
		}
	}
	rows := make([]accessRow, 0, len(project.Access))
	for _, grant := range project.Access {
		if grant.GroupID != "" {
			name := groupNames[grant.GroupID]
			if name == "" {
				name = grant.GroupID
			}
			rows = append(rows, accessRow{
				Subject: "group:" + grant.GroupID, Name: name, Type: "group",
				Level: grant.Level, CanDeploy: grant.CanDeploy,
			})
			continue
		}
		name := userNames[grant.UserID]
		if name == "" {
			name = grant.UserID
		}
		rows = append(rows, accessRow{
			Subject: "user:" + grant.UserID, Name: name, Type: "user",
			Level: grant.Level, CanDeploy: grant.CanDeploy,
		})
	}
	return rows
}

func (s *Server) handleProjectAccess(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	project, ok := s.cfg.Store.Get(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	subjectType, subjectID, ok := strings.Cut(r.PostFormValue("subject"), ":")
	if !ok || subjectID == "" || (subjectType != "group" && subjectType != "user") {
		identityError(w, r, "/deployments/"+id, "Choose a group or user.")
		return
	}
	level := r.PostFormValue("level")
	if accessRank(level) == 0 {
		identityError(w, r, "/deployments/"+id, "Choose an access level.")
		return
	}
	grant := store.AccessGrant{Level: level, CanDeploy: r.PostFormValue("can_deploy") != ""}
	if subjectType == "group" {
		grant.GroupID = subjectID
		if s.cfg.Auth != nil {
			if _, ok := s.cfg.Auth.Group(subjectID); !ok {
				identityError(w, r, "/deployments/"+id, "Group not found.")
				return
			}
		}
	} else {
		grant.UserID = subjectID
		if s.cfg.Auth != nil {
			if _, ok := s.cfg.Auth.User(subjectID); !ok {
				identityError(w, r, "/deployments/"+id, "User not found.")
				return
			}
		}
	}
	grants := make([]store.AccessGrant, 0, len(project.Access)+1)
	for _, existing := range project.Access {
		if subjectType == "group" && existing.GroupID == subjectID {
			continue
		}
		if subjectType == "user" && existing.UserID == subjectID {
			continue
		}
		grants = append(grants, existing)
	}
	grants = append(grants, grant)
	if err := s.cfg.Store.SetProjectAccess(id, grants); err != nil {
		identityError(w, r, "/deployments/"+id, err.Error())
		return
	}
	s.cfg.Store.Audit("project_access_changed", map[string]any{
		"actor": requestActor(r), "project_id": id, "subject": r.PostFormValue("subject"),
		"level": level, "can_deploy": grant.CanDeploy,
	})
	identityNotice(w, r, "/deployments/"+id, "Project access updated.")
}

func (s *Server) handleProjectAccessRemove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	project, ok := s.cfg.Store.Get(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	subject := r.PostFormValue("subject")
	grants := make([]store.AccessGrant, 0, len(project.Access))
	for _, grant := range project.Access {
		if "group:"+grant.GroupID == subject || "user:"+grant.UserID == subject {
			continue
		}
		grants = append(grants, grant)
	}
	if err := s.cfg.Store.SetProjectAccess(id, grants); err != nil {
		identityError(w, r, "/deployments/"+id, err.Error())
		return
	}
	s.cfg.Store.Audit("project_access_removed", map[string]any{
		"actor": requestActor(r), "project_id": id, "subject": subject,
	})
	identityNotice(w, r, "/deployments/"+id, "Project access removed.")
}
