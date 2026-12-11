---
page_title: "unrent_release_rehearsal_schedule Resource - unrent"
subcategory: ""
description: |-
  Re-rehearse the release that is live for one service on a fixed daily or weekly UTC slot, so rehearsal evidence is refreshed before it expires.
---

# unrent_release_rehearsal_schedule (Resource)

Re-rehearse the release that is live for one service on a fixed daily or weekly UTC slot, so rehearsal evidence is refreshed before it expires. The schedule never chooses an image: each run resolves the admitted live release when it is dispatched, and each run still waits for its own passkey approval. It is bound to the release policy revision it was created or resumed under; a policy change pauses it (`pause_reason = "policy_revision_changed"`) until `paused` is set back to false. Changing the schedule's configuration replaces it. Destroy deletes the schedule and keeps its history. Paid plans; needs the `deploy` scope and the admin role.

## Example Usage

```terraform
# Re-rehearse whatever release of "api" is live in production every Monday at 03:00 UTC.
# Each run still waits for its own passkey approval.
resource "unrent_release_rehearsal_schedule" "api_weekly" {
  environment  = "production"
  service      = "api"
  target_agent = "agt_0123456789abcdef"
  platform     = "linux/amd64"
  every        = "week"
  weekday_utc  = 1
  hour_utc     = 3
}
```

## Schema

### Required

- `environment` (String)
- `every` (String)
- `hour_utc` (Number)
- `platform` (String)
- `service` (String)
- `target_agent` (String) The trusted isolated nonproduction server the rehearsals run on.

### Optional

- `paused` (Bool) Pause or resume the schedule. Resuming rebinds it to the current release policy revision; paused time is never caught up.
- `retry_backoff_minutes` (Number) Minutes between attempts in one slot. Default 60.
- `retry_max_attempts` (Number) Dispatch attempts per slot, including the first. Default 2.
- `weekday_utc` (Number) Required when `every = "week"`, and not allowed otherwise. 0 is Sunday.

### Read-Only

- `id` (String)
- `next_slot_at` (String)
- `pause_reason` (String) Why the schedule is paused: `owner`, `policy_revision_changed` or `plan_unavailable`.
- `policy_revision` (Number)
- `state` (String) `active` or `paused`.

## Who owns each field

| Field | Owner |
|---|---|
| `environment` | Terraform |
| `every` | Terraform |
| `hour_utc` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `next_slot_at` | Unrent (read-only: set by the platform, shown in the console) |
| `pause_reason` | Unrent (read-only: set by the platform, shown in the console) |
| `paused` | Terraform when set; left as it is (the console's or the default) when not |
| `platform` | Terraform |
| `policy_revision` | Unrent (read-only: set by the platform, shown in the console) |
| `retry_backoff_minutes` | Terraform when set; left as it is (the console's or the default) when not |
| `retry_max_attempts` | Terraform when set; left as it is (the console's or the default) when not |
| `service` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `target_agent` | Terraform |
| `weekday_utc` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- The schedule never chooses an image: each run resolves the admitted live release when it is dispatched, and each run still waits for its own passkey approval.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_release_rehearsal_schedule.example <environment>/<rsc_…>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_release_rehearsal_schedule.example
  identity = {
    environment = "…"
    id = "…"
  }
}
```
