---
page_title: "unrent_tunnel Resource - unrent"
subcategory: ""
description: |-
  A server's Cloudflare Tunnel (`cloudflared` run by the server's agent): hostnames routed `via = "tunnel"` (`unrent_domain_rules`) reach the server through Cloudflare.
---

# unrent_tunnel (Resource)

A server's Cloudflare Tunnel (`cloudflared` run by the server's agent): hostnames routed `via = "tunnel"` (`unrent_domain_rules`) reach the server through Cloudflare. The tunnel token is write-only: sealed on this machine to the server's public key and sent only as ciphertext, never in the plan or the state, never returned. `public = false` makes the server tunnel-only (no inbound ports). With a Cloudflare DNS connection of the tunnel's account Unrent keeps the tunnel's public hostnames (`hostnames_state` = `synced`); otherwise add them in Cloudflare (`manual`). Needs an org admin. Destroying it stops the tunnel. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "cloudflare_tunnel_token" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

# Run a Cloudflare Tunnel on this server, tunnel-only (no inbound ports). The token is sealed on this machine to the
# server's public key; Unrent never sees it. Route hostnames through it with unrent_domain_rules (via = "tunnel").
resource "unrent_tunnel" "edge" {
  server_id          = "agt_0123456789abcdefgh"
  tunnel_token_wo    = var.cloudflare_tunnel_token
  credential_version = "1" # change it to send a new token
  public             = false
}
```

## Schema

### Required

- `server_id` (String) The server (`agt_…`, see the `unrent_servers` data source).
- `tunnel_token_wo` (String, Sensitive, Write-only: never stored in the plan or state) The tunnel token from Cloudflare (Zero Trust → Networks → Tunnels → the tunnel → Configure; or `cloudflare_zero_trust_tunnel_cloudflared_token`). Write-only (Terraform/OpenTofu ≥ 1.11). Sent on create and whenever another argument or `credential_version` changes.

### Optional

- `credential_version` (String) Change it to send `tunnel_token_wo` again (a new token). A server that runs another tunnel than this one, or whose tunnel failed, shows as a change here.
- `public` (Bool) The server still takes traffic on its public address. `false`: tunnel only, no inbound ports.

### Read-Only

- `account_id` (String) The Cloudflare account id (read from the token on this machine).
- `hostnames_state` (String) `synced` (Unrent keeps the tunnel's public hostnames through a Cloudflare DNS connection of its account), `manual` or `failed`.
- `id` (String) The server id.
- `state` (String) `running`, `starting`, `replacing`, `failed`, …
- `tunnel_id` (String) The tunnel's id (read from the token on this machine).

## Who owns each field

| Field | Owner |
|---|---|
| `account_id` | Unrent (read-only: set by the platform, shown in the console) |
| `credential_version` | Terraform |
| `hostnames_state` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `public` | Terraform when set; left as it is (the console's or the default) when not |
| `server_id` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `tunnel_id` | Unrent (read-only: set by the platform, shown in the console) |
| `tunnel_token_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_tunnel.example <server_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_tunnel.example
  identity = {
    server_id = "…"
  }
}
```
