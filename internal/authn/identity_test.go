package authn

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUsersHaveUniqueIDs(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateUser("alice", "Alice", "", "alice-password-123", false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ProvisionOIDC("sub-bob", "bob@example.test", "Bob", nil, true); err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, u := range m.Users() {
		if !strings.HasPrefix(u.ID, "u_") || len(u.ID) < 4 {
			t.Fatalf("user %s has bad id %q", u.Username, u.ID)
		}
		if seen[u.ID] {
			t.Fatalf("duplicate user id %q", u.ID)
		}
		seen[u.ID] = true
	}
	if len(seen) != 3 {
		t.Fatalf("got %d users, want 3", len(seen))
	}
}

func TestLoadBackfillsAndPersistsUniqueIDs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	legacy := map[string]any{
		"users": []map[string]any{
			{"id": "", "username": "alice", "admin": true},
			{"id": "u_same", "username": "bob"},
			{"id": "u_same", "username": "carol"},
		},
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(path, []byte(strings.Repeat("k", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, u := range m.Users() {
		if u.ID == "" || seen[u.ID] {
			t.Fatalf("user %s still has id %q", u.Username, u.ID)
		}
		seen[u.ID] = true
	}
	// The backfill must survive a restart, not just live in memory.
	reloaded, err := New(path, []byte(strings.Repeat("k", 32)), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range reloaded.Users() {
		if !seen[u.ID] {
			t.Fatalf("reloaded user %s has a new id %q", u.Username, u.ID)
		}
	}
}

func TestCreateUserRequiresPasswordChange(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	u, err := m.CreateUser("alice", "Alice", "alice@example.test", "alice-password-123", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !u.MustChangePassword || u.Source != "local" {
		t.Fatalf("created user = %+v", u)
	}
	if _, ok := m.Principal(u.ID); !ok {
		t.Fatal("new user has no principal")
	}
}

func TestProvisionOIDCCreatesAndSyncsGroups(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	uid, err := m.ProvisionOIDC("sub-alice", "alice@example.test", "Alice", []string{"team-a", "admins"}, true)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := m.Principal(uid)
	if !ok {
		t.Fatal("provisioned user has no principal")
	}
	if p.User.Source != "oidc" || len(p.Groups) != 2 {
		t.Fatalf("provisioned principal = %+v", p)
	}
	if p.Admin {
		t.Fatal("ordinary OIDC group granted admin")
	}

	var admins Group
	for _, g := range m.Groups() {
		if g.Name == "admins" {
			admins = g
		}
	}
	if admins.ID == "" {
		t.Fatal("admins group was not created")
	}
	if err := m.UpdateGroup(admins.ID, admins.Name, true); err != nil {
		t.Fatal(err)
	}
	if p, _ := m.Principal(uid); !p.Admin {
		t.Fatal("admin group did not grant admin")
	}

	local, err := m.CreateGroup("local-team", false)
	if err != nil {
		t.Fatal(err)
	}
	p, _ = m.Principal(uid)
	if err := m.SetUserGroups(uid, append(p.User.Groups, local.ID)); err != nil {
		t.Fatal(err)
	}

	if _, err := m.ProvisionOIDC("sub-alice", "alice@example.test", "Alice", []string{"team-a"}, true); err != nil {
		t.Fatal(err)
	}
	p, _ = m.Principal(uid)
	names := map[string]bool{}
	for _, g := range p.Groups {
		names[g.Name] = true
	}
	if !names["team-a"] {
		t.Error("remaining OIDC group was dropped")
	}
	if !names["local-team"] {
		t.Error("local group membership was dropped")
	}
	if names["admins"] {
		t.Error("removed OIDC group membership survived")
	}
}

func TestLastAdministratorProtected(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	var admin UserView
	for _, u := range m.Users() {
		if u.Admin {
			admin = u
		}
	}
	if admin.ID == "" {
		t.Fatal("no admin")
	}
	if err := m.DeleteUser(admin.ID); err == nil {
		t.Fatal("the last administrator was deleted")
	}
	if err := m.UpdateUser(admin.ID, "", "", false, false); err == nil {
		t.Fatal("the last administrator was demoted")
	}
}

func TestProvisionOIDCDoesNotLinkLocalAccount(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	admin := m.Users()[0]
	if err := m.UpdateUser(admin.ID, "Admin", "admin@example.test", true, false); err != nil {
		t.Fatal(err)
	}
	uid, err := m.ProvisionOIDC("sub-attacker", "admin@example.test", "Attacker", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if uid == admin.ID {
		t.Fatal("OIDC identity was linked to the local admin by email")
	}
	p, ok := m.Principal(uid)
	if !ok || p.Admin {
		t.Fatalf("provisioned identity = %+v, want non-admin", p)
	}
	if p, _ := m.Principal(admin.ID); !p.Admin {
		t.Fatal("local admin lost its admin flag")
	}
}

func TestGroupOnlyAdministratorProtected(t *testing.T) {
	m := testManager(t)
	group, err := m.CreateGroup("Admins", true)
	if err != nil {
		t.Fatal(err)
	}
	user, err := m.CreateUser("only", "Only Admin", "", "only-password-123", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetUserGroups(user.ID, []string{group.ID}); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteUser(user.ID); err == nil {
		t.Fatal("deleted the only group-backed administrator")
	}
	if err := m.UpdateUser(user.ID, user.Name, user.Email, false, true); err == nil {
		t.Fatal("disabled the only group-backed administrator")
	}
	if err := m.SetUserGroups(user.ID, nil); err == nil {
		t.Fatal("removed the only group-backed administrator from its group")
	}
}

func TestProvisionOIDCLinksVerifiedEmail(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "admin-password-123"); err != nil {
		t.Fatal(err)
	}
	admin := m.Users()[0]
	if err := m.UpdateUser(admin.ID, "Admin", "admin@example.test", true, false); err != nil {
		t.Fatal(err)
	}
	uid, err := m.ProvisionOIDC("sub-owner", "admin@example.test", "Admin", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if uid != admin.ID {
		t.Fatalf("verified email linked to %s, want %s", uid, admin.ID)
	}
	if p, _ := m.Principal(uid); !p.Admin {
		t.Fatal("linked user lost the admin role stored on the user ID")
	}
}
