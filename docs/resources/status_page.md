---
page_title: "unrent_status_page Resource - unrent"
subcategory: ""
description: |-
  The organisation's public status page (one per organisation) at `https://status-<slug>.unrent.page`.
---

# unrent_status_page (Resource)

The organisation's public status page (one per organisation) at `https://status-<slug>.unrent.page`. Destroying it unpublishes it. Needs an org admin.

## Example Usage

```terraform
# One status page per organisation.
resource "unrent_status_page" "this" {
  slug        = "acme"
  title       = "Acme status"
  description = "Live status of Acme's services."
  enabled     = true
}
```

## Schema

### Required

- `slug` (String)
- `title` (String)

### Optional

- `description` (String)
- `enabled` (Bool) Published (default true).

### Read-Only

- `id` (String)
- `url` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `description` | Terraform |
| `enabled` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `slug` | Terraform |
| `title` | Terraform |
| `url` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_status_page.example status-page
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_status_page.example
  identity = {
    id = "…"
  }
}
```
