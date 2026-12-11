---
page_title: "unrent_member_access Data Source - unrent"
subcategory: ""
description: |-
  What one member may reach (docs/members.md §3–§6): whether they are restricted, their access grants and their passkeys, with those this organisation revoked.
---

# unrent_member_access (Data Source)

What one member may reach (docs/members.md §3–§6): whether they are restricted, their access grants and their passkeys, with those this organisation revoked. An admin reads anyone's; a member reads their own.

## Example Usage

```terraform
# Whether a member is restricted, their grants in force, and their passkeys.
data "unrent_member_access" "contractor" {
  user_id = "usr_abcdefghij0123456789"
}

output "contractor_grants" {
  value = [for g in data.unrent_member_access.contractor.grants : "${g.scope_kind} ${g.scope}: ${g.role} until ${coalesce(g.expires_at, "revoked")}"]
}
```

## Schema

### Required

- `user_id` (String) The member (`usr_…`).

### Read-Only

- `grants` (Attributes) Grants in force (expired ones are gone).
  - `grants.expires_at` RFC 3339, or null for a lasting grant.
  - `grants.id` `grt_…`
  - `grants.role` `admin`, `developer` or `viewer`.
  - `grants.scope` The project id, environment, or `<environment>/<name>`.
  - `grants.scope_kind` `project`, `environment`, `service` or `database`.
  - `grants.secrets` `none`, `write` or `reveal`.
- `passkeys` (Attributes) Their passkeys that this organisation can accept.
  - `passkeys.created_at` RFC 3339.
  - `passkeys.id` The credential id (for `unrent_passkey_revocation`).
  - `passkeys.revoked` This organisation no longer accepts it.
- `restricted` (Bool) They see and do nothing beyond their project roles and grants.
