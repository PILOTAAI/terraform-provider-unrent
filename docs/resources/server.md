---
page_title: "unrent_server Resource - unrent"
subcategory: ""
description: |-
  A server Unrent creates at a cloud through an `unrent_cloud_connection`.
---

# unrent_server (Resource)

A server Unrent creates at a cloud through an `unrent_cloud_connection`. The plan checks `location`, `server_type` and `image` against the cloud's live lists and shows the monthly list price (`monthly_price`, `currency`, and a plan warning). It boots with a firewall (Locked down: SSH off and the web open, unless set) and a one-time enrolment token bound to its address, joins on its own, and create waits until it is connected (`job_timeout`). Deleting it waits for an approver's passkey in the console, as there (`approval_timeout`): the provider prints the page and the digest the passkey signs and never approves. A server that failed with nothing at the cloud is dismissed without one. Changing the name, location, image or connection is a new server; the server type is changed with the console's passkey-approved resize, the exposure in the console. Needs a developer.

## Example Usage

```terraform
# The plan checks the choices against Hetzner's live lists and shows the monthly price. Destroying it waits for an
# approver's passkey in the console.
resource "unrent_server" "web" {
  connection_id = unrent_cloud_connection.hetzner.id
  name          = "web-1"
  location      = "fsn1"
  server_type   = "cx23"
  image         = "ubuntu-24.04"
}

output "web_monthly_price" {
  value = "${unrent_server.web.monthly_price} ${unrent_server.web.currency}"
}
```

## Schema

### Required

- `connection_id` (String) The `unrent_cloud_connection` (`pcn_…`).
- `image` (String) The image, e.g. `ubuntu-24.04`.
- `location` (String) The region or location, e.g. `fsn1`.
- `name` (String) A hostname label (lowercase letters, digits, dashes).
- `server_type` (String) The size, e.g. `cx23`. Resize an existing server in the console (cost advisor, approved with a passkey), then set the new type here.

### Optional

- `azure_nvme_zone` (String) Azure availability zone for an explicitly zonal NVMe VM. For example, set `azure_nvme_zone = "2"` when the connection's catalogue offers zone 2 for the selected size and resource group region. Unrent verifies the image and VM placement before the server reaches `connected`. Changing this replaces the server.
- `ssh` (String) SSH when it is created: `off` (default), `from` (the addresses in `ssh_from`; needs `ssh_public_key`) or `tailscale`.
- `ssh_from` (List[String]) With `ssh = "from"`: up to 10 addresses or CIDRs.
- `ssh_public_key` (String) An OpenSSH public key line to install (Unrent never sets a password). Set when the server is created.
- `web` (String) Ports 80 and 443 when it is created: `public` (default here: always open), `on_demand` (open only while a service with a web address runs there, closed an hour after the last one leaves) or `closed` (served through a tunnel).

### Read-Only

- `agent_id` (String) The server's id in Unrent once it joined (`agt_…`), for `agent_id`/`server_id` of other resources.
- `cloud` (String) The connection's cloud, e.g. `hetzner`.
- `cloud_server_id` (String) The server's id at the cloud.
- `currency` (String) `EUR` or `USD`.
- `id` (String) `psv_…`
- `ipv4` (String) Its public IPv4 address.
- `ipv6` (String) Its public IPv6 address or network.
- `monthly_price` (String) The cloud's monthly list price of `server_type` in `location` when it was planned (from the connection's live price list).
- `status` (String) `creating`, `booting`, `installing`, `connected`, `failed` or `deleting`.

## Who owns each field

| Field | Owner |
|---|---|
| `agent_id` | Unrent (read-only: set by the platform, shown in the console) |
| `azure_nvme_zone` | Terraform |
| `cloud` | Unrent (read-only: set by the platform, shown in the console) |
| `cloud_server_id` | Unrent (read-only: set by the platform, shown in the console) |
| `connection_id` | Terraform |
| `currency` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `image` | Terraform |
| `ipv4` | Unrent (read-only: set by the platform, shown in the console) |
| `ipv6` | Unrent (read-only: set by the platform, shown in the console) |
| `location` | Terraform |
| `monthly_price` | Unrent (read-only: set by the platform, shown in the console) |
| `name` | Terraform |
| `server_type` | Terraform |
| `ssh` | Terraform when set; left as it is (the console's or the default) when not |
| `ssh_from` | Terraform |
| `ssh_public_key` | Terraform |
| `status` | Unrent (read-only: set by the platform, shown in the console) |
| `web` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Deleting it waits for an approver's passkey in the console, as there (`approval_timeout`): the provider prints the page and the digest the passkey signs and never approves.
- Changing the name, location, image or connection is a new server; the server type is changed with the console's passkey-approved resize, the exposure in the console.
- `server_type`: Resize an existing server in the console (cost advisor, approved with a passkey), then set the new type here.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_server.example psv_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_server.example
  identity = {
    id = "…"
  }
}
```
