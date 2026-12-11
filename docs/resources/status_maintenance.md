---
page_title: "unrent_status_maintenance Resource - unrent"
subcategory: ""
description: |-
  A scheduled maintenance window on the status page (`unrent_status_page`): while it runs, its components read as under maintenance and automatic incidents are held back; subscribers are told when it is scheduled, starts, ends or is cancelled.
---

# unrent_status_maintenance (Resource)

A scheduled maintenance window on the status page (`unrent_status_page`): while it runs, its components read as under maintenance and automatic incidents are held back; subscribers are told when it is scheduled, starts, ends or is cancelled. A window lasts at most 7 days and starts within a year. Unrent cannot edit a maintenance window: a change cancels this one and schedules a new one, and subscribers are told of both. Writing the same instant another way (`+01:00` instead of `Z`) changes nothing. Destroy cancels a window that has not ended (subscribers are told); a window that is over only leaves the state. A window cancelled in the console before it ended is scheduled again by the next apply. Incidents are events, not configuration: post them in the console, CLI or API.

## Example Usage

```terraform
# A maintenance window on the status page: its components read as under maintenance while it runs, and subscribers
# are told when it is scheduled, starts and ends. Changing it cancels it and schedules a new one.
resource "unrent_status_maintenance" "db_upgrade" {
  title      = "Database upgrade"
  body       = "Checkout may be unavailable for up to five minutes."
  components = [unrent_status_component.web.id, unrent_status_component.api.id]
  starts_at  = "2027-01-10T02:00:00Z"
  ends_at    = "2027-01-10T03:00:00Z"
}
```

## Schema

### Required

- `body` (String) What happens and what users may notice (1–5000 characters).
- `components` (Set[String]) The `unrent_status_component` ids under maintenance (1–50).
- `ends_at` (String) RFC 3339, after `starts_at`, at most 7 days later. A different instant replaces the window.
- `starts_at` (String) RFC 3339, e.g. `2026-12-01T02:00:00Z`. A different instant replaces the window.
- `title` (String) Shown on the page and in notifications (1–200 characters). Unrent cannot edit a maintenance window: a change cancels this one and schedules a new one, and subscribers are told of both.

### Read-Only

- `id` (String) `mnt_…`.
- `state` (String) `scheduled`, `in_progress`, `completed` or `cancelled`.

## Who owns each field

| Field | Owner |
|---|---|
| `body` | Terraform |
| `components` | Terraform |
| `ends_at` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `starts_at` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `title` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_status_maintenance.example mnt_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_status_maintenance.example
  identity = {
    id = "…"
  }
}
```
