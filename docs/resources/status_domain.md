---
page_title: "unrent_status_domain Resource - unrent"
subcategory: ""
description: |-
  The status page (`unrent_status_page`, which needs its `slug` first) served on one of your own names, at most three per page.
---

# unrent_status_domain (Resource)

The status page (`unrent_status_page`, which needs its `slug` first) served on one of your own names, at most three per page. It starts `pending` with the DNS `records` to create: a TXT record proving ownership and a CNAME to `status-<slug>.unrent.page` (DNS only, not proxied). Unrent checks them on its own schedule (every few minutes at first), then claims the name for this organisation and has its certificate issued: `provisioning`, then `active`. The provider does not wait for that, so the records can come from the same configuration. A name whose ownership record stays missing is released (`failed`); fix the record and check it again in the console or with `POST …/status-page/domains/{host}/check`. A name a service, a trust page or another organisation uses is refused. Destroy releases the name.

## Example Usage

```terraform
# The status page on your own name. Create its `records` (the ownership TXT record and the CNAME to
# status-<slug>.unrent.page) at your DNS provider, e.g. with that provider's Terraform resources; Unrent then claims
# the name and issues its certificate (state: pending, provisioning, active).
resource "unrent_status_domain" "status" {
  host = "status.example.com"
  # The page needs its address (slug) before it can have a custom domain.
  depends_on = [unrent_status_page.this]
}
```

## Schema

### Required

- `host` (String) A lower-case domain name such as `status.example.com` (no wildcard; not an unrent.dev or unrent.page name).

### Read-Only

- `id` (String) The host.
- `reasons` (List[String]) What is still missing, as of the last check.
- `records` (List[Object["name":String, "type":String, "value":String]]) The DNS records to create: `{ type, name, value }`, the ownership TXT record then the CNAME.
- `state` (String) `pending`, `provisioning`, `active` or `failed`.

## Who owns each field

| Field | Owner |
|---|---|
| `host` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `reasons` | Unrent (read-only: set by the platform, shown in the console) |
| `records` | Unrent (read-only: set by the platform, shown in the console) |
| `state` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_status_domain.example <host>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_status_domain.example
  identity = {
    host = "…"
  }
}
```
