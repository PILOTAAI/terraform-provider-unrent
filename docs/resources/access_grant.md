---
page_title: "unrent_access_grant Resource - unrent"
subcategory: ""
description: |-
  A member's role in one project, environment, service or database (docs/members.md §4), for good or until `expires_at`.
---

# unrent_access_grant (Resource)

A member's role in one project, environment, service or database (docs/members.md §4), for good or until `expires_at`. It is what a restricted member (`unrent_member.restricted`) may see and do; for other members it can raise their role there. A grant widens access, so creating it waits for an admin's passkey in the console: the provider prints the page and waits up to `approval_timeout`, and never confirms. Destroying it revokes it at once. Any change replaces it. Needs an org admin's token with the `manage` scope.

## Example Usage

```terraform
# A contractor who sees only what they are granted (docs/members.md §3–§4).
resource "unrent_member" "contractor" {
  user_id    = "usr_abcdefghij0123456789"
  role       = "developer"
  restricted = true
}

# Developer in staging, may set secrets there but never read them, until the end of March. Creating a grant waits for
# an admin's passkey in the console; destroying it revokes it at once.
resource "unrent_access_grant" "contractor_staging" {
  user_id    = unrent_member.contractor.user_id
  scope_kind = "environment"
  scope      = "staging"
  role       = "developer"
  secrets    = "write" # none, write or reveal
  expires_at = "2027-03-31T23:59:59Z"
  reason     = "Checkout redesign"
}

# Read-only on one production service.
resource "unrent_access_grant" "contractor_web_logs" {
  user_id    = unrent_member.contractor.user_id
  scope_kind = "service"
  scope      = "production/web"
  role       = "viewer"
}
```

## Schema

### Required

- `role` (String) `admin` (in a project or environment only), `developer` or `viewer`.
- `scope` (String) A project id (`prj_…`), an environment name, or `<environment>/<name>` for a service or database.
- `scope_kind` (String) `project`, `environment`, `service` or `database`.
- `user_id` (String) The member (`usr_…`).

### Optional

- `expires_at` (String) When the grant ends (RFC 3339, at most 366 days ahead). Unset: until revoked.
- `reason` (String) Why (at most 200 characters), shown to admins and in the audit log.
- `secrets` (String) What they may do with secrets there: `none`, `write` (set, never read) or `reveal`. Default: `write` for a developer or admin, `none` for a viewer (who can have nothing else).

### Read-Only

- `granted_by` (String) The admin who confirmed it.
- `id` (String) The grant (`grt_…`).

## Who owns each field

| Field | Owner |
|---|---|
| `expires_at` | Terraform |
| `granted_by` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `reason` | Terraform |
| `role` | Terraform |
| `scope` | Terraform |
| `scope_kind` | Terraform |
| `secrets` | Terraform when set; left as it is (the console's or the default) when not |
| `user_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- A grant widens access, so creating it waits for an admin's passkey in the console: the provider prints the page and waits up to `approval_timeout`, and never confirms.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_access_grant.example <user_id>/grt_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_access_grant.example
  identity = {
    id = "…"
    user_id = "…"
  }
}
```
