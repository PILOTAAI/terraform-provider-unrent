---
page_title: "unrent_passkey_revocation Resource - unrent"
subcategory: ""
description: |-
  A member's passkey that this organisation no longer accepts (docs/members.md §6): not for signing in, not for sessions opened with it, not for approvals.
---

# unrent_passkey_revocation (Resource)

A member's passkey that this organisation no longer accepts (docs/members.md §6): not for signing in, not for sessions opened with it, not for approvals. The passkey itself is the person's and is not deleted. Creating it (revoke) and destroying it (restore) each wait for an admin's passkey in the console: the provider prints the page and waits up to `approval_timeout`, and never confirms. Refused at once: your own passkey, an owner's passkey by a non-owner, and the last working passkey of the last owner who has one. The `unrent_member_access` data source lists a member's passkeys. Needs an org admin's token with the `manage` scope.

## Example Usage

```terraform
data "unrent_member_access" "ada" {
  user_id = "usr_0123456789abcdefghij"
}

# A lost laptop: this organisation stops accepting that passkey (sign-in, its sessions, approvals). Revoking and
# restoring (destroy) each wait for an admin's passkey in the console. The passkey itself is never deleted.
resource "unrent_passkey_revocation" "ada_laptop" {
  user_id       = data.unrent_member_access.ada.user_id
  credential_id = data.unrent_member_access.ada.passkeys[0].id
  reason        = "Laptop reported lost"
}
```

## Schema

### Required

- `credential_id` (String) The passkey's credential id (base64url), as `unrent_member_access` lists it.
- `user_id` (String) The member (`usr_…`).

### Optional

- `reason` (String) Why (at most 200 characters), shown to admins and in the audit log.

### Read-Only

- `id` (String) `<user_id>/<credential_id>`.
- `revoked_by` (String) The admin who confirmed it.

## Who owns each field

| Field | Owner |
|---|---|
| `credential_id` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `reason` | Terraform |
| `revoked_by` | Unrent (read-only: set by the platform, shown in the console) |
| `user_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- A member's passkey that this organisation no longer accepts (docs/members.md §6): not for signing in, not for sessions opened with it, not for approvals.
- The passkey itself is the person's and is not deleted.
- Creating it (revoke) and destroying it (restore) each wait for an admin's passkey in the console: the provider prints the page and waits up to `approval_timeout`, and never confirms.
- Refused at once: your own passkey, an owner's passkey by a non-owner, and the last working passkey of the last owner who has one.
- The `unrent_member_access` data source lists a member's passkeys.
- `credential_id`: The passkey's credential id (base64url), as `unrent_member_access` lists it.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_passkey_revocation.example <user_id>/<credential_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_passkey_revocation.example
  identity = {
    credential_id = "…"
    user_id = "…"
  }
}
```
