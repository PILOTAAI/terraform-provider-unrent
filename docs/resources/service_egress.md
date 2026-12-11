---
page_title: "unrent_service_egress Resource - unrent"
subcategory: ""
description: |-
  The address of one server that a service's containers leave from to the internet (Service → Networking → Outbound address): an address a partner API allowlists, or separate addresses for mail and the rest.
---

# unrent_service_egress (Resource)

The address of one server that a service's containers leave from to the internet (Service → Networking → Outbound address): an address a partner API allowlists, or separate addresses for mail and the rest. The setting is per server: each server only offers the addresses its own interfaces hold (see the console for each server's selectable addresses and why others are not), so a service on several servers needs one resource per server. Every change is a policy job (app.egress.set): the provider prints the approval page and waits for approvers' passkeys (one per run with change sets), and never approves; the server's agent checks the address again and refuses one it does not hold. Destroying it is a policy job too: the service leaves by the server's default route again. Needs an admin of the environment. A change made in the console shows as drift; one made between the refresh and the apply is reported, and nothing is sent. While the address is not on the server (DHCP, a floating IP moved), a refresh warns and `status` says `blocked` or `fallback`.

## Example Usage

```terraform
# The api service leaves to the internet from the address a partner allowlists, on each of its two servers (each
# server offers only its own addresses: Service → Networking → Outbound address lists them). A policy job: the apply
# prints the approval page and waits for approvers' passkeys; the server's agent checks the address again.
resource "unrent_service_egress" "api_fra" {
  environment = "production"
  service     = unrent_service.api.name
  server_id   = "agt_0123456789abcdefgh"
  ipv4        = "203.0.113.10"
  ipv6        = "2001:db8:10::10" # any spelling of the address; sent in canonical form
  # on_missing = "block" (the default): no outbound traffic while the address is not on the server
}

resource "unrent_service_egress" "api_hel" {
  environment = "production"
  service     = unrent_service.api.name
  server_id   = "agt_1123456789abcdefgh"
  ipv4        = "198.51.100.20"
  on_missing  = "default" # leave by the server's default route while the address is missing
}
```

## Schema

### Required

- `environment` (String) The service's environment.
- `server_id` (String) The server (`agt_…`, see the `unrent_servers` data source); the service must run on it.
- `service` (String) The service (it may be set before the service's first deploy on that server).

### Optional

- `ipv4` (String) An IPv4 address this server reported as selectable. Unset: IPv4 leaves by the default route.
- `ipv6` (String) An IPv6 address this server reported as selectable, in any spelling (it is sent in canonical form: `2001:DB8::1` and `2001:db8::1` are the same address). Unset: IPv6 leaves by the default route. At least one of `ipv4` and `ipv6` is set (with neither, remove the resource).
- `on_missing` (String) What happens while the address is not on the server: `block` (default: no outbound traffic to public destinations, nothing leaves from an address that is now someone else's) or `default` (the server's default route until it is back).
- `override_file` (Bool) Change fields an `unrent.toml` sets anyway (the API's `override_file`: audited, and shown as drift until the file applies again). Without it, a change to such a field is refused at plan time (or at apply where it cannot be checked earlier), naming the file.

### Read-Only

- `approve_url` (String) The page of that change in the console while it waits.
- `generation` (Number) The setting's generation on this server (the API numbers each change; the agent never goes back).
- `id` (String) `<environment>/<service>/<server_id>`.
- `missing` (List[String]) The chosen addresses the server does not hold right now.
- `pending_job_id` (String) A change of this setting that waits or runs (asked for in the console, or by an apply that stopped waiting for it), if any; the next apply that wants the same setting waits for it instead of asking again.
- `status` (String) The setting's state on the server: `active`, `fallback` (the address is missing: leaving by the default route), `blocked` (the address is missing: no outbound traffic), `error`, or `pending_report` (applied, not reported yet).

## Who owns each field

| Field | Owner |
|---|---|
| `approve_url` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `generation` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `ipv4` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `ipv6` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `missing` | Unrent (read-only: set by the platform, shown in the console) |
| `on_missing` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `override_file` | Terraform (sends the audited override of fields an `unrent.toml` sets) |
| `pending_job_id` | Unrent (read-only: set by the platform, shown in the console) |
| `server_id` | Terraform |
| `service` | Terraform |
| `status` | Unrent (read-only: set by the platform, shown in the console) |

**`unrent.toml`.** When the service's repository has an `unrent.toml` that sets one of these fields, the file wins: a change is refused at plan time, naming the file; `override_file = true` changes it anyway (audited, and shown as drift until the file applies again).

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Every change is a policy job (app.egress.set): the provider prints the approval page and waits for approvers' passkeys (one per run with change sets), and never approves; the server's agent checks the address again and refuses one it does not hold.
- Destroying it is a policy job too: the service leaves by the server's default route again.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_service_egress.example <environment>/<service>/<server_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_service_egress.example
  identity = {
    environment = "…"
    server_id = "…"
    service = "…"
  }
}
```
