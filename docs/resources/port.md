---
page_title: "unrent_port Resource - unrent"
subcategory: ""
description: |-
  A server's public TCP/UDP ports (anything that is not HTTP through the ingress: a game server, MQTT, SIP).
---

# unrent_port (Resource)

A server's public TCP/UDP ports (anything that is not HTTP through the ingress: a game server, MQTT, SIP). Each port or range reaches a service on that server, from anywhere or only from `allow_from` networks. The resource owns the server's whole set: a port added in the console shows as drift and is removed on apply. Every change is a policy job: the provider prints the approval page and waits for approvers' passkeys (one per run with change sets); the server's agent checks the set again. 22, 80 and 443, the WireGuard mesh's ports and databases are never published (a database has its own external access on `unrent_database`). Needs an org admin. Destroying it closes every port (a policy job too).

## Example Usage

```terraform
# This server's public ports: a Minecraft server open to one network, a UDP range for media. A policy job: the apply
# prints the approval page and waits for approvers' passkeys.
resource "unrent_port" "game_1" {
  server_id    = "agt_0123456789abcdefgh"
  acknowledged = true # these ports are reachable from the internet
  ports = [
    { port = 25565, protocol = "tcp", environment = "production", service = "game", target_port = 25565, allow_from = ["203.0.113.0/24"] },
    { port = 30000, port_end = 30099, protocol = "udp", environment = "production", service = "media", target_port = 30000 },
  ]
}
```

## Schema

### Required

- `ports` (Attributes) The public ports (at most 20 entries and 200 ports, counting every port of a range). An empty set closes them all.
  - `ports.allow_from` Source networks (CIDR, IPv4 or IPv6) that may connect. Unset: anywhere.
  - `ports.environment` The environment of the service it reaches.
  - `ports.idle_timeout_s` Seconds without data before the forwarder closes a connection (TCP: 60–86400, unset 600) or forgets a client's UDP session (10–3600, unset 60). Long-lived device sessions (GPS trackers, MQTT) need more than the default.
  - `ports.port` The public port (22, 80 and 443 are reserved).
  - `ports.port_end` The last port of a range (at most 100 ports); the service's ports follow from `target_port`.
  - `ports.protocol` `tcp` or `udp`.
  - `ports.proxy_protocol` `v1`: the service receives a PROXY protocol v1 header carrying the client's address and port (TCP only; the forwarder cannot send v2). Unset: none.
  - `ports.service` The service it reaches (it must run on this server).
  - `ports.target_port` The service's port (the first one, for a range).
- `server_id` (String) The server (`agt_…`, see the `unrent_servers` data source).

### Optional

- `acknowledged` (Bool) Set `true` to confirm these ports are reachable from the internet (from anywhere unless `allow_from` lists networks), as the console asks. Required with any port.

### Read-Only

- `id` (String) The server id.

## Who owns each field

| Field | Owner |
|---|---|
| `acknowledged` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `ports` | Terraform |
| `server_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Every change is a policy job: the provider prints the approval page and waits for approvers' passkeys (one per run with change sets); the server's agent checks the set again.
- Destroying it closes every port (a policy job too).

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_port.example <server_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_port.example
  identity = {
    server_id = "…"
  }
}
```
