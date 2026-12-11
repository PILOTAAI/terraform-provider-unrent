---
page_title: "unrent_acme_delegation Resource - unrent"
subcategory: ""
description: |-
  An ACME challenge delegation: create the CNAME `record_name` → `record_value` at your DNS host (for example with your DNS provider's Terraform resource), and a wildcard `*.<zone>` domain then gets its certificate by DNS-01 without any DNS credential stored at Unrent.
---

# unrent_acme_delegation (Resource)

An ACME challenge delegation: create the CNAME `record_name` → `record_value` at your DNS host (for example with your DNS provider's Terraform resource), and a wildcard `*.<zone>` domain then gets its certificate by DNS-01 without any DNS credential stored at Unrent. The record stays the same for the zone. Unrent checks it soon after it is added, then on a schedule; `state` says what it saw. It cannot be removed while a wildcard of the zone relies on it and no `unrent_dns_connection` covers the zone. Needs a developer.

## Example Usage

```terraform
# A wildcard certificate for *.example.net without storing a DNS credential at Unrent: create this CNAME at your DNS
# host (e.g. with your DNS provider's own Terraform resource), then route *.example.net with unrent_domain.
resource "unrent_acme_delegation" "example_net" {
  zone = "example.net"
}

output "acme_delegation_record" {
  value = {
    type  = unrent_acme_delegation.example_net.record_type
    name  = unrent_acme_delegation.example_net.record_name
    value = unrent_acme_delegation.example_net.record_value
  }
}
```

## Schema

### Required

- `zone` (String) The zone, e.g. `example.com` (it covers `*.example.com`).

### Read-Only

- `error` (String) What the last check found wrong, if anything.
- `id` (String) The zone.
- `record_name` (String) `_acme-challenge.<zone>`.
- `record_type` (String) `CNAME`.
- `record_value` (String) The target: `<label>.acme.unrent.page`, unguessable and the same for this zone and organisation.
- `state` (String) `pending` until the CNAME is seen, then `verified`.

## Who owns each field

| Field | Owner |
|---|---|
| `error` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `record_name` | Unrent (read-only: set by the platform, shown in the console) |
| `record_type` | Unrent (read-only: set by the platform, shown in the console) |
| `record_value` | Unrent (read-only: set by the platform, shown in the console) |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `zone` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_acme_delegation.example <zone>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_acme_delegation.example
  identity = {
    zone = "…"
  }
}
```
