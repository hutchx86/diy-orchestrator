package web

import (
	"net/http"

	"github.com/hutchx86/diy-orchestrator/internal/authn"
	"github.com/hutchx86/diy-orchestrator/internal/store"
)

// accessRank orders the three project levels.
func accessRank(level string) int {
	switch level {
	case store.AccessView:
		return 1
	case store.AccessEdit:
		return 2
	case store.AccessDecommission:
		return 3
	default:
		return 0
	}
}

// principal returns the signed-in user. Tests and the no-auth dev mode get an
// admin principal; OIDC-only legacy mode also acts as admin because it has no
// local user store to resolve against.
func (s *Server) principal(r *http.Request) (authn.Principal, bool) {
	if p, ok := authn.PrincipalFromContext(r.Context()); ok {
		return p, true
	}
	if s.cfg.Auth == nil {
		return authn.Principal{
			User:  authn.UserView{ID: "local", Username: "local", Admin: true},
			Admin: true,
		}, true
	}
	return authn.Principal{}, false
}

func (s *Server) isAdmin(r *http.Request) bool {
	p, ok := s.principal(r)
	return ok && p.Admin
}

// projectGrant returns the highest level and the deploy bit for one user.
// Admins bypass grants.
func projectGrant(project store.ProjectView, p authn.Principal) (string, bool) {
	if p.Admin {
		return store.AccessDecommission, true
	}
	groups := make(map[string]bool, len(p.Groups))
	for _, g := range p.Groups {
		groups[g.ID] = true
	}
	level := ""
	canDeploy := false
	for _, grant := range project.Access {
		if grant.UserID != "" && grant.UserID != p.User.ID {
			continue
		}
		if grant.GroupID != "" && !groups[grant.GroupID] {
			continue
		}
		if accessRank(grant.Level) > accessRank(level) {
			level = grant.Level
		}
		if grant.CanDeploy {
			canDeploy = true
		}
	}
	return level, canDeploy
}

func canProject(project store.ProjectView, p authn.Principal, want string) bool {
	level, _ := projectGrant(project, p)
	return accessRank(level) >= accessRank(want) && accessRank(want) > 0
}

// accessibleProjects drops projects the principal cannot read.
func (s *Server) accessibleProjects(r *http.Request, projects []store.ProjectView) []store.ProjectView {
	p, ok := s.principal(r)
	if !ok {
		return nil
	}
	if p.Admin {
		return projects
	}
	out := make([]store.ProjectView, 0, len(projects))
	for _, project := range projects {
		if canProject(project, p, store.AccessView) {
			out = append(out, project)
		}
	}
	return out
}

func (s *Server) canAccessProject(r *http.Request, project store.ProjectView, want string) bool {
	p, ok := s.principal(r)
	return ok && canProject(project, p, want)
}

// requireAdmin rejects signed-in non-admins from account and integration
// management.
func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.isAdmin(r) {
			http.Error(w, "administrator access required", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) canViewProjectID(r *http.Request, id string) bool {
	project, ok := s.cfg.Store.Get(id)
	return ok && s.canAccessProject(r, project, store.AccessView)
}

// requireAdminAPI rejects signed-in non-admins from the admin JSON surface.
func (s *Server) requireAdminAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.isAdmin(r) {
			writeJSONError(w, http.StatusForbidden, "admin_required", "administrator access required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireProject hides projects the user cannot read and enforces the requested
// level. A missing grant answers 404 so the project list is not probeable.
func (s *Server) requireProject(want string, needDeploy bool) func(http.HandlerFunc) http.Handler {
	return func(next http.HandlerFunc) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			project, ok := s.cfg.Store.Get(r.PathValue("id"))
			if !ok {
				http.NotFound(w, r)
				return
			}
			if s.integrationDisabled(projectKind(project)) {
				http.NotFound(w, r)
				return
			}
			p, ok := s.principal(r)
			if !ok {
				http.Redirect(w, r, "/auth/login", http.StatusFound)
				return
			}
			if !canProject(project, p, want) {
				http.NotFound(w, r)
				return
			}
			if needDeploy {
				if _, deploy := projectGrant(project, p); !deploy {
					http.Error(w, "deploy access is required for this project", http.StatusForbidden)
					return
				}
			}
			next(w, r)
		})
	}
}

// actorID is the stable local user ID for token ownership and audit fields.
func (s *Server) actorID(r *http.Request) string {
	if p, ok := s.principal(r); ok && p.User.ID != "" {
		return p.User.ID
	}
	return ""
}
