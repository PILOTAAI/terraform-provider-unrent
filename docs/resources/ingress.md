---
page_title: "unrent_ingress Resource - unrent"
subcategory: ""
description: |-
  Who holds ports 80 and 443 on a server: `caddy` (Unrent's ingress, the default), `traefik`, or `external` — your own proxy forwards the server's hostnames (`hostnames`) to Unrent's ingress on `127.0.0.1:<listen_port>` (or, from the Docker network `network`, to `http://unrent-ingress:80`) and terminates TLS itself; Unrent then stops publishing 80/443 and issuing certificates there.
---

# unrent_ingress (Resource)

Who holds ports 80 and 443 on a server: `caddy` (Unrent's ingress, the default), `traefik`, or `external` — your own proxy forwards the server's hostnames (`hostnames`) to Unrent's ingress on `127.0.0.1:<listen_port>` (or, from the Docker network `network`, to `http://unrent-ingress:80`) and terminates TLS itself; Unrent then stops publishing 80/443 and issuing certificates there. Every change is a policy job: the provider prints the approval page and waits for approvers' passkeys. Needs an org admin. Destroying it gives 80/443 back to Caddy (a policy job too).

## Example Usage

```terraform
# Your own proxy (in the Docker network "proxy") holds 80/443 and TLS on this server and forwards its hostnames to
# Unrent's ingress. A policy job: the apply waits for approvers' passkeys.
resource "unrent_ingress" "edge_1" {
  server_id    = "agt_0123456789abcdefgh"
  mode         = "external"
  listen_port  = 8480
  network      = "proxy"
  acknowledged = true
}
```

## Schema

### Required

- `mode` (String) `caddy`, `traefik` or `external`.
- `server_id` (String) The server (`agt_…`, see the `unrent_servers` data source).

### Optional

- `acknowledged` (Bool) `external`: set `true` to confirm your proxy holds 80/443 and TLS for the server's hostnames, as the console asks.
- `listen_port` (Number) `external`: the loopback port your proxy forwards to (default 8480; not one of the server's public ports).
- `network` (String) `external`: the Docker network your proxy runs on (it then reaches the ingress as `http://unrent-ingress:80`).

### Read-Only

- `driver` (String) The proxy Unrent runs on the server (`caddy` or `traefik`).
- `hostnames` (List[String]) The hostnames the server serves (what an external proxy must forward).
- `id` (String) The server id.

## Who owns each field

| Field | Owner |
|---|---|
| `acknowledged` | Terraform |
| `driver` | Unrent (read-only: set by the platform, shown in the console) |
| `hostnames` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `listen_port` | Terraform when set; left as it is (the console's or the default) when not |
| `mode` | Terraform |
| `network` | Terraform |
| `server_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Every change is a policy job: the provider prints the approval page and waits for approvers' passkeys.
- Destroying it gives 80/443 back to Caddy (a policy job too).

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_ingress.example <server_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_ingress.example
  identity = {
    server_id = "…"
  }
}
```
