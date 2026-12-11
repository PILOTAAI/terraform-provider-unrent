---
page_title: "unrent_log_settings Resource - unrent"
subcategory: ""
description: |-
  One server's log retention: its services' redacted logs kept as daily archives, encrypted to the organisation's recovery kit, in an off-site storage target of that server for `retention_days`.
---

# unrent_log_settings (Resource)

One server's log retention: its services' redacted logs kept as daily archives, encrypted to the organisation's recovery kit, in an off-site storage target of that server for `retention_days`. The target must have passed its test and the server must hold the recovery kit's recipient (both set up in the console or with `unrent_storage_target`). Every change is a policy job in place that waits for an approver's passkey. Needs an org admin. Destroy stops keeping logs; archives already in the bucket stay there. Reading and downloading archives stay in the console (they are decrypted in the browser).

## Example Usage

```terraform
# Keep this server's logs for 90 days as daily archives in its tested off-site target, encrypted to the recovery
# kit (a policy job: the apply waits for an approver's passkey).
resource "unrent_log_settings" "web_1" {
  server_id      = "agt_0123456789abcdefgh"
  storage_id     = unrent_storage_target.r2.target_id
  retention_days = 90
}
```

## Schema

### Required

- `retention_days` (Number) Days archives are kept (1–3650).
- `server_id` (String)
- `storage_id` (String) An off-site `unrent_storage_target` of the server that passed its test (not `local`).

### Read-Only

- `id` (String) The server id.
- `state` (String) `set` once the server applied it.

## Who owns each field

| Field | Owner |
|---|---|
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `retention_days` | Terraform |
| `server_id` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `storage_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Every change is a policy job in place that waits for an approver's passkey.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_log_settings.example <server_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_log_settings.example
  identity = {
    server_id = "…"
  }
}
```
