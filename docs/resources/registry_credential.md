---
page_title: "unrent_registry_credential Resource - unrent"
subcategory: ""
description: |-
  A username and password for a private registry (an allowed host: `unrent_registry_host`, or a built-in one), for image services (`unrent_service.registry_credential_id`).
---

# unrent_registry_credential (Resource)

A username and password for a private registry (an allowed host: `unrent_registry_host`, or a built-in one), for image services (`unrent_service.registry_credential_id`). The password is write-only: sealed on this machine to each server that pulls with it, never in the plan or the state, never returned. Changing the username, `credentials_version` or the servers sends the password from the configuration again (sealed again); the id and the services using it stay. Needs an org admin. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "registry_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

# The password is sealed on this machine to every server of the organisation; it never reaches the state.
# An image service pulls with it through registry_credential_id = unrent_registry_credential.acme.id.
resource "unrent_registry_credential" "acme" {
  registry            = unrent_registry_host.acme.host
  username            = "deploy"
  password_wo         = var.registry_password
  credentials_version = "1" # change it to send a new password
}
```

## Schema

### Required

- `password_wo` (String, Sensitive, Write-only: never stored in the plan or state) The password or token (write-only, Terraform/OpenTofu ≥ 1.11): sealed to each server, never stored.
- `registry` (String) The registry host, e.g. `ghcr.io` or `registry.example.com:5000`.
- `username` (String)

### Optional

- `credentials_version` (String) Change it to send a new `password_wo` (any other change sends it too).
- `server_ids` (Set[String]) The servers that can open the password (`agt_…`). Unset: every server of the organisation when it is sealed; a server added later needs a new `credentials_version` (or its id here).

### Read-Only

- `id` (String) `rcr_…`
- `used_by` (List[String]) The services (`<environment>/<name>`) that pull with it.

## Who owns each field

| Field | Owner |
|---|---|
| `credentials_version` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `password_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `registry` | Terraform |
| `server_ids` | Terraform when set; left as it is (the console's or the default) when not |
| `used_by` | Unrent (read-only: set by the platform, shown in the console) |
| `username` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_registry_credential.example rcr_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_registry_credential.example
  identity = {
    id = "…"
  }
}
```
