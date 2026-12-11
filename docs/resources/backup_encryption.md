---
page_title: "unrent_backup_encryption Resource - unrent"
subcategory: ""
description: |-
  The organisation's backup recipient (one per organisation): every server encrypts each backup to it before it leaves the server.
---

# unrent_backup_encryption (Resource)

The organisation's backup recipient (one per organisation): every server encrypts each backup to it before it leaves the server. Only the PUBLIC half of the recovery kit: make the identity with `age-keygen` where it stays (it is what restores backups if Unrent is gone), and give its `age1…` recipient here; an `AGE-SECRET-KEY-…` is refused. Setting or changing it is a policy job on every server: the provider prints the approval page and waits for approvers' passkeys; a server enrolled later gets it on its own (its job waits for an approval too, which the next apply waits for). A recipient used before cannot come back. Off-site targets (`unrent_offsite_target`, `unrent_storage_target`) need it on their server first. Needs an org admin. Destroy only forgets it: backup encryption cannot be turned off.

## Example Usage

```terraform
# Make the identity where it stays (it restores backups if Unrent is gone), e.g. on an offline machine:
#   age-keygen -o unrent-recovery.key    # prints "Public key: age1…"
# Only that public key goes here; never the AGE-SECRET-KEY line.
# A policy job on every server: the apply waits until approvers approve it with their passkeys.
resource "unrent_backup_encryption" "this" {
  recipient = "age1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq"
  kit_saved = true
}
```

## Schema

### Required

- `kit_saved` (Bool) `true`: the identity is saved where Unrent cannot read it. Unrent never sees it and cannot show it again; without it no backup can be restored once Unrent is gone.
- `recipient` (String) The age X25519 recipient (`age1…`, the public key). A change rotates: new backups are encrypted to the new recipient, older ones still need the old identity.

### Read-Only

- `id` (String)
- `key_id` (String) The kit's id (`rk_…`), made here at each new recipient.
- `servers` (List[String]) Every server of the organisation (sorted).
- `set_on` (List[String]) The servers that hold the recipient (sorted).

## Who owns each field

| Field | Owner |
|---|---|
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `key_id` | Unrent (read-only: set by the platform, shown in the console) |
| `kit_saved` | Terraform |
| `recipient` | Terraform |
| `servers` | Unrent (read-only: set by the platform, shown in the console) |
| `set_on` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Setting or changing it is a policy job on every server: the provider prints the approval page and waits for approvers' passkeys; a server enrolled later gets it on its own (its job waits for an approval too, which the next apply waits for).

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_backup_encryption.example backup-encryption
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_backup_encryption.example
  identity = {
    id = "…"
  }
}
```
