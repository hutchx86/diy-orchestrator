package web

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/hutchx86/diy-orchestrator/internal/authn"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

type groupOption struct {
	ID      string
	Name    string
	Checked bool
}

type userOption struct {
	ID       string
	Username string
	Checked  bool
}

type userRow struct {
	authn.UserView
	GroupNames   string
	IsSelf       bool
	GroupOptions []groupOption
}

type usersData struct {
	baseData
	Notice string
	Error  string
	Users  []userRow
	Groups []authn.Group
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
	groups := s.cfg.Auth.Groups()
	groupNames := make(map[string]string, len(groups))
	for _, g := range groups {
		groupNames[g.ID] = g.Name
	}
	self, _ := s.principal(r)
	data := usersData{
		baseData: s.newBase(w, r, "Users", "Local and Authentik accounts.", "users"),
		Notice:   r.URL.Query().Get("notice"),
		Error:    r.URL.Query().Get("error"),
		Groups:   groups,
	}
	for _, u := range s.cfg.Auth.Users() {
		names := make([]string, 0, len(u.Groups))
		for _, gid := range u.Groups {
			if name := groupNames[gid]; name != "" {
				names = append(names, name)
			}
		}
		row := userRow{
			UserView: u, GroupNames: strings.Join(names, ", "),
			IsSelf: self.User.ID == u.ID,
		}
		for _, g := range groups {
			checked := false
			for _, gid := range u.Groups {
				if gid == g.ID {
					checked = true
					break
				}
			}
			row.GroupOptions = append(row.GroupOptions, groupOption{ID: g.ID, Name: g.Name, Checked: checked})
		}
		data.Users = append(data.Users, row)
	}
	s.render(w, "users", data)
}

func identityNotice(w http.ResponseWriter, r *http.Request, page, msg string) {
	q := url.Values{"notice": {msg}}
	http.Redirect(w, r, page+"?"+q.Encode(), http.StatusSeeOther)
}

func identityError(w http.ResponseWriter, r *http.Request, page, msg string) {
	q := url.Values{"error": {msg}}
	http.Redirect(w, r, page+"?"+q.Encode(), http.StatusSeeOther)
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
		identityError(w, r, "/users", err.Error())
		return
	}
	s.cfg.Store.Audit("user_created", map[string]any{"actor": requestActor(r), "user_id": user.ID, "username": user.Username})
	identityNotice(w, r, "/users", "User "+user.Username+" created. They must change the temporary password at first sign-in.")
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if err := s.cfg.Auth.UpdateUser(id, r.PostFormValue("name"), r.PostFormValue("email"),
		r.PostFormValue("admin") != "", r.PostFormValue("disabled") != ""); err != nil {
		identityError(w, r, "/users", err.Error())
		return
	}
	s.cfg.Store.Audit("user_updated", map[string]any{"actor": requestActor(r), "user_id": id})
	identityNotice(w, r, "/users", "User updated.")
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
	identityNotice(w, r, "/users", "Temporary password set. The user must change it at next sign-in.")
}

func (s *Server) handleUserGroups(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	if err := s.cfg.Auth.SetUserGroups(id, r.PostForm["groups"]); err != nil {
		identityError(w, r, "/users", err.Error())
		return
	}
	s.cfg.Store.Audit("user_groups_changed", map[string]any{"actor": requestActor(r), "user_id": id})
	identityNotice(w, r, "/users", "Group membership updated.")
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Auth == nil {
		http.Error(w, "authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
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
