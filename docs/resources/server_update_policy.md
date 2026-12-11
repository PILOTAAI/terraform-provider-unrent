---
page_title: "unrent_server_update_policy Resource - unrent"
subcategory: ""
description: |-
  One server's agent-update preferences, overriding the organisation's (Servers → Agent releases in the console): the release channel, the deferral, and whether Unrent's staged platform rollout updates it automatically.
---

# unrent_server_update_policy (Resource)

One server's agent-update preferences, overriding the organisation's (Servers → Agent releases in the console): the release channel, the deferral, and whether Unrent's staged platform rollout updates it automatically. An attribute left out follows the organisation. With `automatic = false` the rollout never updates the server: it updates only when someone asks (Update on its page, Update all servers, `unrent server update`). A preference only decides when the rollout reaches the server: it never makes an update happen and never lifts a halt, the kill switch or the agent's own signature checks. Needs the organisation's **owner** (as the organisation's own preferences) and the `manage` scope; no job and no passkey. Destroying this resource gives the server back to the organisation's preferences.

## Example Usage

```terraform
# One server's agent-update preferences, over the organisation's (Servers → Agent releases). Needs the owner.
# A canary server takes agent releases first; the database server waits a week after its stage and the build
# server is left to people: it updates only when someone asks (Update on its page, or `unrent server update`).
resource "unrent_server_update_policy" "canary" {
  server_id = "agt_0123456789abcdefgh"
  channel   = "beta"
}

resource "unrent_server_update_policy" "database" {
  server_id  = "agt_1123456789abcdefgh"
  channel    = "stable"
  defer_days = 7
}

resource "unrent_server_update_policy" "builder" {
  server_id = "agt_2123456789abcdefgh"
  automatic = false
}
```

## Schema

### Required

- `server_id` (String)

### Optional

- `automatic` (Bool) `false` opts the server out of the platform rollout: it updates only when someone asks. Default `true`.
- `channel` (String) `stable` (updates once the rollout's stage covers the server, plus the deferral) or `beta` (as soon as a rollout starts). Unset: the organisation's channel.
- `defer_days` (Number) Days after the server's rollout stage began before it updates (stable only: the beta channel cannot defer). Unset: the organisation's deferral.

### Read-Only

- `effective_channel` (String) The channel the rollout applies to this server (its own, else the organisation's).
- `effective_defer_days` (Number) The deferral the rollout applies to this server (always 0 on the beta channel).
- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `automatic` | Terraform when set; left as it is (the console's or the default) when not |
| `channel` | Terraform |
| `defer_days` | Terraform |
| `effective_channel` | Unrent (read-only: set by the platform, shown in the console) |
| `effective_defer_days` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `server_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Needs the organisation's **owner** (as the organisation's own preferences) and the `manage` scope; no job and no passkey.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_server_update_policy.example <server_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_server_update_policy.example
  identity = {
    server_id = "…"
  }
}
```
