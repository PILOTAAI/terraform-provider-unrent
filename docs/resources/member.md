---
page_title: "unrent_member Resource - unrent"
subcategory: ""
description: |-
  The role and approver flag of someone who is already a member of the organisation (invite people with `unrent_invitation`).
---

# unrent_member (Resource)

The role and approver flag of someone who is already a member of the organisation (invite people with `unrent_invitation`). Destroying it removes them from the organisation. Every change waits for an admin's passkey in the console, as in the console itself (an owner's where ownership is involved): the provider prints the page and waits up to `approval_timeout`, and never confirms. Refused at once, as in the console: ownership granted or taken by a non-owner, demoting or removing the last owner, an approver without a registered passkey, removing yourself. An approver change then reaches every server as `policy.approvers.set`, approved by the current approvers. `status = "suspended"` suspends them (docs/members.md §2): they keep their membership, role and project roles, every session ends and every token of theirs is refused until `status = "active"` reactivates them; that too waits for a passkey (an owner's for an owner). Needs an org admin's token with the `manage` scope.

## Example Usage

```terraform
# Someone who already joined (unrent_invitation, or SSO). Every change waits for an admin's passkey in the console:
# the apply prints the page and waits (approval_timeout), and never confirms it itself.
resource "unrent_member" "ada" {
  user_id  = "usr_0123456789abcdefghij"
  role     = "admin"
  approver = true # they need a registered passkey first

  # Destroying this resource removes them from the organisation.
  lifecycle {
    prevent_destroy = true
  }
}

# Suspended: signed out and refused everywhere until status = "active" again; role, project roles and tokens are kept.
resource "unrent_member" "suspended_contractor" {
  user_id = "usr_klmnopqrst0123456789"
  status  = "suspended"
  reason  = "Contract paused until March"
}

# Restricted: sees and does nothing beyond their project roles and unrent_access_grant (docs/members.md §3).
# Restricting applies at once; lifting it waits for an admin's passkey.
resource "unrent_member" "auditor" {
  user_id    = "usr_9876543210abcdefghij"
  role       = "viewer"
  restricted = true
}
```

## Schema

### Required

- `user_id` (String) The member (`usr_…`; the `unrent_members` data source lists them).

### Optional

- `approver` (Bool) Approves destructive and policy jobs with their passkey. They need a registered passkey first. Unset: left as it is.
- `reason` (String) Why they are suspended (at most 200 characters), shown to admins and in the audit log. Sent only when suspending.
- `restricted` (Bool) A restricted member (developer or viewer only) sees and does nothing beyond their project roles and `unrent_access_grant`s (docs/members.md §3). Restricting applies at once; lifting the restriction widens access, so it waits for an admin's passkey. Unset: left as it is.
- `role` (String) `owner`, `admin`, `developer` or `viewer`. Unset: left as it is.
- `status` (String) `active` or `suspended`. A suspended member is signed out and refused everywhere (console, API, CLI, MCP, CI) until reactivated, and keeps their role, project roles and tokens for then. Unset: left as it is.

### Read-Only

- `email` (String)
- `has_passkey` (Bool) They have a registered passkey (needed to be an approver).
- `id` (String) The member's user id.
- `name` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `approver` | Terraform when set; left as it is (the console's or the default) when not |
| `email` | Unrent (read-only: set by the platform, shown in the console) |
| `has_passkey` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `name` | Unrent (read-only: set by the platform, shown in the console) |
| `reason` | Terraform |
| `restricted` | Terraform when set; left as it is (the console's or the default) when not |
| `role` | Terraform when set; left as it is (the console's or the default) when not |
| `status` | Terraform when set; left as it is (the console's or the default) when not |
| `user_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- The role and approver flag of someone who is already a member of the organisation (invite people with `unrent_invitation`).
- Every change waits for an admin's passkey in the console, as in the console itself (an owner's where ownership is involved): the provider prints the page and waits up to `approval_timeout`, and never confirms.
- Refused at once, as in the console: ownership granted or taken by a non-owner, demoting or removing the last owner, an approver without a registered passkey, removing yourself.
- An approver change then reaches every server as `policy.approvers.set`, approved by the current approvers.
- `status = "suspended"` suspends them (docs/members.md §2): they keep their membership, role and project roles, every session ends and every token of theirs is refused until `status = "active"` reactivates them; that too waits for a passkey (an owner's for an owner).
- `approver`: Approves destructive and policy jobs with their passkey.
- `approver`: They need a registered passkey first.
- `has_passkey`: They have a registered passkey (needed to be an approver).
- `restricted`: Restricting applies at once; lifting the restriction widens access, so it waits for an admin's passkey.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_member.example <user_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_member.example
  identity = {
    user_id = "…"
  }
}
```
