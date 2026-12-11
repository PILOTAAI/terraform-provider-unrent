---
page_title: "unrent_domain Resource - unrent"
subcategory: ""
description: |-
  A custom domain routed to a service (`*.<zone>` for a wildcard; `www = true` also routes `www.<apex>`).
---

# unrent_domain (Resource)

A custom domain routed to a service (`*.<zone>` for a wildcard; `www = true` also routes `www.<apex>`). It serves with TLS once its DNS verifies: create the `records` (e.g. with your DNS provider's Terraform resources), or let a DNS connection do it.

## Example Usage

```terraform
resource "unrent_domain" "shop" {
  environment = "production"
  service     = unrent_service.web.name
  host        = "shop.example.com"
  www         = true
  # Optional: Unrent creates the records below in example.com through this connection.
  dns_connection_id = unrent_dns_connection.example_com.id
}

# The records to create at your DNS provider: the ownership TXT record, then A/AAAA (or a CNAME).
output "shop_dns_records" {
  value = unrent_domain.shop.records
}
```

## Schema

### Required

- `environment` (String) Changed in place (with `service`): the domain, and its www, route to the new service and keep their ownership, verification and rules. Refused when its rules would not hold there (basic auth sealed to other servers, forward auth to another environment's service, a tunnel route): change `unrent_domain_rules` first.
- `host` (String)
- `service` (String) Changed in place, like `environment`. Point the DNS records at the new service's servers if they differ (`records` shows them).

### Optional

- `dns_connection_id` (String) An `unrent_dns_connection` whose zone covers this domain: Unrent creates the `records` through it (for `www` too) and checks the domain again, when the domain is added, moved to another service or given another connection. Refused unless it is the connection that covers the domain (the longest connected zone that contains it). Removing it leaves the records in place.
- `www` (Bool)

### Read-Only

- `dns_records_synced` (Bool) With `dns_connection_id`: whether the last attempt to create the records worked. After a failure (shown as a warning) the next plan tries again.
- `id` (String)
- `records` (List[Object["name":String, "type":String, "value":String]]) DNS records to create: the ownership TXT record, then A/AAAA (or a CNAME alternative).
- `state` (String) pending, verified, active, …

## Who owns each field

| Field | Owner |
|---|---|
| `dns_connection_id` | Terraform |
| `dns_records_synced` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `host` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `records` | Unrent (read-only: set by the platform, shown in the console) |
| `service` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `www` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_domain.example <host>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_domain.example
  identity = {
    host = "…"
  }
}
```
