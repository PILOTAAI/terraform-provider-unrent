---
page_title: "unrent_mesh Resource - unrent"
subcategory: ""
description: |-
  An environment's WireGuard mesh (its servers reach each other's services and databases by name, only within the environment) and its environment key (secrets sealed once to the environment instead of to each server).
---

# unrent_mesh (Resource)

An environment's WireGuard mesh (its servers reach each other's services and databases by name, only within the environment) and its environment key (secrets sealed once to the environment instead of to each server). Each server makes its own WireGuard key; only public keys reach Unrent. The environment key is made on this machine, wrapped to every server of the environment and forgotten: only its public recipient and the wraps are sent, never the identity, and nothing secret is in the state. Giving the key to a server that joined since, and rotating it, are policy jobs: the provider prints the approval page and waits for approvers' passkeys. Needs the environment's admin. Destroying it turns the mesh off; the environment key stays until the environment is deleted. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
# Production's servers reach each other's services and databases over WireGuard, and production has an environment
# key (made on this machine, wrapped to each server, never stored): secrets are sealed once to the environment.
# Giving the key to a new server, and rotating it, wait for approvers' passkeys.
resource "unrent_mesh" "production" {
  environment     = "production"
  enabled         = true
  environment_key = true
  key_rotation    = "2026-11" # change it to rotate the key
}
```

## Schema

### Required

- `environment` (String) The environment.

### Optional

- `enabled` (Bool) The mesh is on (it needs the environment to run on at least two servers).
- `environment_key` (Bool) The environment has a key held by every one of its servers: made on this machine if there is none, and given (a policy job, approvers' passkeys) to each server that joined since. A server without it shows as a change. `false` leaves the key as it is (it cannot be deleted).
- `key_rotation` (String) Change it to rotate the environment key (a policy job, approvers' passkeys): a remaining server makes a new key, re-seals every secret sealed to the environment and wraps it to exactly the environment's servers. A server that left the environment but still holds the key shows as a change here.

### Read-Only

- `addresses` (Map[String]) Each server's mesh address (10.89.0.0/16), by server id.
- `id` (String) The environment.
- `key_recipient` (String) The environment key's public recipient (`age1…`): what secrets are sealed to.
- `key_servers` (Map[String]) Each server's state of the key (`installed`, `missing`, `wrapping`, `stale`, …), by server id.
- `key_version` (Number) The environment key's version (1, then one more per rotation).
- `listen_port` (Number) The WireGuard port on every server (UDP).
- `server_states` (Map[String]) Each server's mesh state (`applied`, `joining`, `failed`, `off`, …), by server id.

## Who owns each field

| Field | Owner |
|---|---|
| `addresses` | Unrent (read-only: set by the platform, shown in the console) |
| `enabled` | Terraform when set; left as it is (the console's or the default) when not |
| `environment` | Terraform |
| `environment_key` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `key_recipient` | Unrent (read-only: set by the platform, shown in the console) |
| `key_rotation` | Terraform |
| `key_servers` | Unrent (read-only: set by the platform, shown in the console) |
| `key_version` | Unrent (read-only: set by the platform, shown in the console) |
| `listen_port` | Unrent (read-only: set by the platform, shown in the console) |
| `server_states` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Giving the key to a server that joined since, and rotating it, are policy jobs: the provider prints the approval page and waits for approvers' passkeys.
- `environment_key`: The environment has a key held by every one of its servers: made on this machine if there is none, and given (a policy job, approvers' passkeys) to each server that joined since.
- `key_rotation`: Change it to rotate the environment key (a policy job, approvers' passkeys): a remaining server makes a new key, re-seals every secret sealed to the environment and wraps it to exactly the environment's servers.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_mesh.example <environment>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_mesh.example
  identity = {
    environment = "…"
  }
}
```
