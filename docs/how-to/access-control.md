# Access control

Administrators manage accounts on **Users** and **Groups** in the sidebar.
Administrators bypass project grants and see every project.

## Accounts

New local users receive a temporary password that must be changed at first
sign-in. Authentik users are created on their first OIDC login, and their
`groups` claim is synchronised on every login. Mark a group **Admin group** to
make its members orchestrator administrators, including the Authentik group
they arrive in. Local group assignments are kept when the provider syncs;
OIDC-sourced memberships are replaced.

For Authentik, add a `groups` property mapping to the provider so the ID token
carries group names. The default profile and email scopes are not enough.

OIDC accounts match by provider subject first, then by email only when the
provider marks the email verified. A verified email can link an existing local
account by user ID; roles and groups stay on that local user. An account already
linked to one subject is never re-linked to another. An unverified email never
links and creates a separate account. The provider must mark the email verified
unless `DIY_ORCHESTRATOR_OIDC_ALLOW_UNVERIFIED_EMAIL=1` is set.

## Project grants

Every deployment has a **Project access** panel. Grant a group or a user one of
three levels:

- **View only**: read the deployment, reports, history, keys and commands.
- **Edit**: view plus keys, commands, settings, rename, Protect and host
  assignment.
- **Decommission**: edit plus deleting the deployment, revoking its keys and
  uninstalling it from a host.

A project can carry several group and user grants; the highest matching grant
wins. `Can deploy` is set per grant and allows quick or host deployment for that
project. Users with no group see only projects granted directly to them.

Fleet, Deployments, Alerts and Activity are filtered to the projects the
signed-in user can read. A missing grant is reported as 404, not 403, so the UI
does not reveal projects the user cannot see.
