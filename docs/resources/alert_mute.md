---
page_title: "unrent_alert_mute Resource - unrent"
subcategory: ""
description: |-
  Mutes one alert rule on one server or on every server until a fixed time.
---

# unrent_alert_mute (Resource)

Mutes one alert rule on one server or on every server until a fixed time. Muted alerts are still recorded and shown, not notified; when the mute ends, an alert still firing is notified. The alert rules themselves are fixed by design (docs/alerts.md §2). Changing `until`, `rule` or `server_id` changes the same mute in place; a mute that has ended stays in the state with `active = false` (it is not muted again) and a later `until` replaces it. Needs a developer.

## Example Usage

```terraform
# Mute disk usage alerts on one server during a planned migration. Once until has passed the mute stays in the
# state as ended (active = false); a later until replaces it.
resource "unrent_alert_mute" "migration" {
  rule      = "disk_usage"
  server_id = "agt_0123456789abcdef"
  until     = "2026-12-01T08:00:00Z"
}
```

## Schema

### Required

- `rule` (String) The alert rule, e.g. `disk_usage`, `backup_late`, `service_down` (docs/alerts.md §2; the API refuses any other).
- `until` (String) When the mute ends (RFC 3339, e.g. `2026-12-01T08:00:00Z`): 5 minutes to 7 days after the apply that sets it.

### Optional

- `server_id` (String) The server (`agt_…`); unset: every server.

### Read-Only

- `active` (Bool) Whether the mute is still in force (false once `until` has passed).
- `id` (String) `mut_…`

## Who owns each field

| Field | Owner |
|---|---|
| `active` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `rule` | Terraform |
| `server_id` | Terraform |
| `until` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_alert_mute.example mut_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_alert_mute.example
  identity = {
    id = "…"
  }
}
```
