---
page_title: "unrent_enrollment_token Resource - unrent"
subcategory: ""
description: |-
  A one-time enrollment token kept in the state, for a server Unrent did not create whose cloud-init goes into an ordinary argument such as `user_data` of `hcloud_server` or `aws_instance` (both engines refuse an ephemeral value there).
---

# unrent_enrollment_token (Resource)

A one-time enrollment token kept in the state, for a server Unrent did not create whose cloud-init goes into an ordinary argument such as `user_data` of `hcloud_server` or `aws_instance` (both engines refuse an ephemeral value there). It is created once, with the installer line and a cloud-init script that runs it (`user_data`), all three **sensitive values stored in the state**. That is acceptable because the token works **once, within 15 minutes**, in manage mode, and with `ip` only from that address; **the server joins pending**: it gets read-only inventory jobs only until an admin confirms it with their own passkey in the console (Servers → Waiting for confirmation), which no token can do; after use or expiry the token is inert, and destroying or rotating this resource ends an unused one at once. Still, treat the state as secret, as always. A refresh reports whether the token was used (`state`, `used`, `agent_id`, `join`) or expired but **never replaces it**, so the server's `user_data` and the server stay as they are; change `rotate` to get a new token (and a new server, through its `user_data`). Prefer the ephemeral `unrent_enrollment_token`, never stored, wherever the cloud provider has a write-only user-data argument or a `remote-exec` provisioner can run the installer. Cannot be imported (Unrent never returns a token again). Needs an org admin, and the organisation needs an approver with a passkey.

## Example Usage

```terraform
# A one-time enrollment token kept in the state, for the user_data of a server Unrent did not create. Ordinary
# arguments such as hcloud_server.user_data refuse an ephemeral value, so this resource keeps the token (sensitive) in
# the state: it works once, within 15 minutes, only from `ip`, and the server joins pending until an admin confirms it
# with their passkey in the console. Where the cloud provider has a write-only user-data argument, or a remote-exec
# provisioner can run the installer, prefer the ephemeral unrent_enrollment_token: it is never stored.
variable "byo_reserved_ipv4" {
  type        = string
  description = "A reserved public IPv4 address the new server will use (e.g. hcloud_primary_ip.app.ip_address), so the token works only from it."
}

resource "unrent_enrollment_token" "app" {
  ip = var.byo_reserved_ipv4

  # Change a value to get a new token, and with it a new server (its user_data changes). A used or expired token
  # never replaces anything by itself.
  rotate = {
    server = "app-1"
  }
}

# With the Hetzner Cloud provider (hetznercloud/hcloud), the token goes straight into the server's user_data; the
# token expires 15 minutes after it is created, so create both in the same apply:
#
# resource "hcloud_primary_ip" "app" {
#   name          = "app"
#   type          = "ipv4"
#   datacenter    = "fsn1-dc14"
#   assignee_type = "server"
#   auto_delete   = false
# }
#
# resource "unrent_enrollment_token" "app" {
#   ip = hcloud_primary_ip.app.ip_address
# }
#
# resource "hcloud_server" "app" {
#   name        = "app"
#   server_type = "cx22"
#   image       = "ubuntu-24.04"
#   datacenter  = "fsn1-dc14"
#   user_data   = unrent_enrollment_token.app.user_data
#   public_net {
#     ipv4 = hcloud_primary_ip.app.id
#   }
# }

# The server then joins pending: an admin confirms it with their passkey at the page unrent_enrollment_token.app.confirm
# names. Once it has, the token's state reads used and join confirmed; the plan stays empty.
output "app_join" {
  value = unrent_enrollment_token.app.join
}
```

## Schema

### Optional

- `ip` (String) The public IPv4 or IPv6 address the server connects to Unrent from: the token then works only from it (IPv6: its /64). Use a reserved address (e.g. `hcloud_primary_ip`) so it is known before the server.
- `rotate` (Map[String]) Arbitrary values that, when changed, replace the token with a new one (like the `keepers` of `random_*`), e.g. `{ server = "v2" }`. Nothing else replaces it.

### Read-Only

- `agent_id` (String) The server (`agt_…`) that enrolled with it.
- `bound_ip` (String) The address or /64 the token works from; null: any.
- `confirm` (String) Where an admin confirms the server with their passkey once it joined.
- `expired` (Bool) Unused and past `expires_at` (or ended): it can no longer enroll anything.
- `expires_at` (String) When the token stops working unused (RFC 3339): 15 minutes after it was created, so create the server in the same apply.
- `id` (String) `enr_…`: names the token (a prefix of its SHA-256), never the token.
- `install_command` (String, Sensitive) The documented installer line with the token: run it as root on the server.
- `join` (String) That server's join: `pending` until an admin confirms it with their passkey in the console, then `confirmed` (or `dismissed`).
- `state` (String) `open`, `used` or `expired`, as of the last refresh. Informational: it never replaces the resource.
- `token` (String, Sensitive) The token (`unr_enr_…`), stored in the state.
- `used` (Bool) A server enrolled with the token.
- `used_at` (String) When a server enrolled with it (RFC 3339).
- `user_data` (String, Sensitive) A cloud-init shell script that runs the installer at first boot: the server's `user_data`.

## Who owns each field

| Field | Owner |
|---|---|
| `agent_id` | Unrent (read-only: set by the platform, shown in the console) |
| `bound_ip` | Unrent (read-only: set by the platform, shown in the console) |
| `confirm` | Unrent (read-only: set by the platform, shown in the console) |
| `expired` | Unrent (read-only: set by the platform, shown in the console) |
| `expires_at` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `install_command` | Unrent (read-only: set by the platform, shown in the console) |
| `ip` | Terraform |
| `join` | Unrent (read-only: set by the platform, shown in the console) |
| `rotate` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `token` | Unrent (read-only: set by the platform, shown in the console) |
| `used` | Unrent (read-only: set by the platform, shown in the console) |
| `used_at` | Unrent (read-only: set by the platform, shown in the console) |
| `user_data` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- That is acceptable because the token works **once, within 15 minutes**, in manage mode, and with `ip` only from that address; **the server joins pending**: it gets read-only inventory jobs only until an admin confirms it with their own passkey in the console (Servers → Waiting for confirmation), which no token can do; after use or expiry the token is inert, and destroying or rotating this resource ends an unused one at once.
- Needs an org admin, and the organisation needs an approver with a passkey.
- `confirm`: Where an admin confirms the server with their passkey once it joined.
- `join`: That server's join: `pending` until an admin confirms it with their passkey in the console, then `confirmed` (or `dismissed`).

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

Not supported: Unrent never returns a token again (it keeps only its hash), so an imported one would have no token, installer line or `user_data`. Create a new one; an unused old token expires within 15 minutes.
