---
page_title: "unrent_release_rehearsal Resource - unrent"
subcategory: ""
description: |-
  Request an intent-bound managed rehearsal on a trusted isolated nonproduction agent.
---

# unrent_release_rehearsal (Resource)

Request an intent-bound managed rehearsal on a trusted isolated nonproduction agent. Unrent fixes the image, digest, health check and resource limits from the frozen release intent; Terraform cannot supply commands, environment, mounts or network overrides. Destroy forgets this record and does not delete immutable evidence. Needs the `deploy` scope and may wait for passkey approval.

## Example Usage

```terraform
resource "unrent_release_rehearsal" "candidate" {
  environment   = "staging"
  deployment_id = "dep_0123456789abcdef0123"
  platform      = "linux/amd64"
  target_agent  = "agt_0123456789abcdef"
  request_id    = "release-rehearsal-2026-12-04"
}
```

## Schema

### Required

- `deployment_id` (String)
- `environment` (String)
- `platform` (String)
- `request_id` (String)
- `target_agent` (String)

### Read-Only

- `eligible` (Bool)
- `id` (String)
- `job_id` (String)
- `outcome` (String)
- `state` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `deployment_id` | Terraform |
| `eligible` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `job_id` | Unrent (read-only: set by the platform, shown in the console) |
| `outcome` | Unrent (read-only: set by the platform, shown in the console) |
| `platform` | Terraform |
| `request_id` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `target_agent` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Needs the `deploy` scope and may wait for passkey approval.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

Not supported: a rehearsal is a one-time request bound to a frozen release intent. Keep it in configuration; its evidence stays in Unrent after destroy.
