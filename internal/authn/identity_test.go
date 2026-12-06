package authn

import "testing"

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
	uid, err := m.ProvisionOIDC("sub-alice", "alice@example.test", "Alice", []string{"team-a", "admins"})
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

	if _, err := m.ProvisionOIDC("sub-alice", "alice@example.test", "Alice", []string{"team-a"}); err != nil {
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
