---
page_title: "unrent_autopilot Resource - unrent"
subcategory: ""
description: |-
  An environment's patch autopilot (one per environment): unattended patching, which updates, how a run rolls out, and the weekly reboot window (UTC).
---

# unrent_autopilot (Resource)

An environment's patch autopilot (one per environment): unattended patching, which updates, how a run rolls out, and the weekly reboot window (UTC). The window is when reboots are scheduled; a reboot in it still waits for approver passkeys unless the window is also signed into each server's local policy. `sign_reboot_window = true` asks for that: one `policy.reboot.window.set` per server that does not hold the window yet, each a policy job held for approver passkeys exactly as in the console. The provider prints the approval page and waits (`approval_timeout`); it never approves. A server that later joins the environment, or holds another window, reads back as `sign_reboot_window = false`, so the next plan signs again. A server holds one window: environments that share servers should share a window. Resuming halted reboots, audits, patch runs and reboots are actions and stay in the console, CLI and MCP. Destroying the resource puts the defaults back (attended, security updates, 600 s soak, waves of 2, no window) and, with `sign_reboot_window = true`, removes the signed window from the servers (held for passkeys too). Needs an admin of the environment's project and the `manage` scope (never a CI token).

## Example Usage

```terraform
# Security updates install by themselves in staging, one server at a time, and reboots happen on Sunday at 03:00 UTC
# with nobody present: the window is signed into each server's local policy (apply waits for approvers' passkeys).
resource "unrent_autopilot" "staging" {
  environment  = "staging"
  unattended   = true
  scope        = "security"
  soak_seconds = 900
  wave_size    = 1
  reboot_window = {
    days           = ["sun"]
    start_hour     = 3
    duration_hours = 2
  }
  sign_reboot_window = true
}
```

## Schema

### Required

- `environment` (String)

### Optional

- `reboot_window` (Attributes) The weekly reboot window, in UTC. Unset: none (pending reboots are not scheduled).
  - `reboot_window.days` Days it opens: `sun`, `mon`, `tue`, `wed`, `thu`, `fri`, `sat`.
  - `reboot_window.duration_hours` How long it stays open, 1–12 hours.
  - `reboot_window.start_hour` Hour it opens, 0–23 UTC.
- `scope` (String) Which updates: `security` (default) or `all`.
- `sign_reboot_window` (Bool) Sign the window (or, without one, its removal) into each server's local policy, so a reboot inside it needs no passkey. Each server's change is a policy job held for approver passkeys; apply waits for them. Default false: the servers' signed windows are left as they are.
- `soak_seconds` (Number) Seconds a wave runs healthy before the next one starts (0–86400). Default 600.
- `unattended` (Bool) Patch runs start by themselves at night (reboots inside the window). Default false: an admin starts them.
- `wave_size` (Number) Servers patched at once after the canary (1–10). Default 2.

### Read-Only

- `id` (String)
- `reboot_window_label` (String) The window as the console shows it, e.g. `Sun, Wed 03:00–05:00 UTC`.
- `reboot_window_signed` (Bool) Every server of the environment holds the window in its signed policy.
- `servers` (Attributes) Each server of the environment and whether its signed policy holds the window: `signed`, `not_signed`, `differs` (another window) or `update_agent` (too old to hold one).
  - `servers.name` 
  - `servers.server_id` 
  - `servers.state` 

## Who owns each field

| Field | Owner |
|---|---|
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `reboot_window` | Terraform |
| `reboot_window_label` | Unrent (read-only: set by the platform, shown in the console) |
| `reboot_window_signed` | Unrent (read-only: set by the platform, shown in the console) |
| `scope` | Terraform when set; left as it is (the console's or the default) when not |
| `servers` | Unrent (read-only: set by the platform, shown in the console) |
| `sign_reboot_window` | Terraform when set; left as it is (the console's or the default) when not |
| `soak_seconds` | Terraform when set; left as it is (the console's or the default) when not |
| `unattended` | Terraform when set; left as it is (the console's or the default) when not |
| `wave_size` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- The window is when reboots are scheduled; a reboot in it still waits for approver passkeys unless the window is also signed into each server's local policy.
- `sign_reboot_window = true` asks for that: one `policy.reboot.window.set` per server that does not hold the window yet, each a policy job held for approver passkeys exactly as in the console.
- The provider prints the approval page and waits (`approval_timeout`); it never approves.
- Destroying the resource puts the defaults back (attended, security updates, 600 s soak, waves of 2, no window) and, with `sign_reboot_window = true`, removes the signed window from the servers (held for passkeys too).
- `sign_reboot_window`: Sign the window (or, without one, its removal) into each server's local policy, so a reboot inside it needs no passkey.
- `sign_reboot_window`: Each server's change is a policy job held for approver passkeys; apply waits for them.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_autopilot.example <environment>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_autopilot.example
  identity = {
    environment = "…"
  }
}
```
