---
page_title: "unrent_invitation Resource - unrent"
subcategory: ""
description: |-
  An emailed invitation to join the organisation with a role (`admin`, `developer` or `viewer`; ownership is never sent by email).
---

# unrent_invitation (Resource)

An emailed invitation to join the organisation with a role (`admin`, `developer` or `viewer`; ownership is never sent by email). It is created pending: an admin confirms it with their passkey in the console (the step-up the console asks of an inviting admin), and only then is it made and mailed; the provider prints the page and waits up to `approval_timeout`, and never confirms. Refused under SSO enforcement, for a member's address, an address already invited and at the member limit. After the person joins, `state` is `accepted` and their role is `unrent_member`'s. Destroying a pending invitation revokes its link. Needs an org admin's token with the `manage` scope.

## Example Usage

```terraform
# Created pending: an admin confirms it with their passkey in the console, then the invitation is mailed
# (a single-use link valid for 7 days). Once they join, manage their role with unrent_member.
resource "unrent_invitation" "grace" {
  email = "grace@example.com"
  role  = "developer"
}
```

## Schema

### Required

- `email` (String) The address to invite (lower case).
- `role` (String) `admin`, `developer` or `viewer`. A change makes a new invitation (the old link is revoked).

### Read-Only

- `expires_at` (Number) When the link stops working (ms since the epoch).
- `id` (String) `inv_…`
- `invited_by` (String) The admin who confirmed it with their passkey.
- `state` (String) `pending`, `expired` or `accepted` (a revoked invitation leaves the state and is planned again).

## Who owns each field

| Field | Owner |
|---|---|
| `email` | Terraform |
| `expires_at` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `invited_by` | Unrent (read-only: set by the platform, shown in the console) |
| `role` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- It is created pending: an admin confirms it with their passkey in the console (the step-up the console asks of an inviting admin), and only then is it made and mailed; the provider prints the page and waits up to `approval_timeout`, and never confirms.
- `invited_by`: The admin who confirmed it with their passkey.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_invitation.example inv_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_invitation.example
  identity = {
    id = "…"
  }
}
```
