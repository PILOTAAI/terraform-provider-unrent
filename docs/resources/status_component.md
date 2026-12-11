---
page_title: "unrent_status_component Resource - unrent"
subcategory: ""
description: |-
  A component of the status page: a service's health, an HTTPS probe of one of the organisation's verified domains or default hostnames, or both.
---

# unrent_status_component (Resource)

A component of the status page: a service's health, an HTTPS probe of one of the organisation's verified domains or default hostnames, or both.

## Example Usage

```terraform
# A component that follows a service's health.
resource "unrent_status_component" "web" {
  name     = "Web shop"
  position = 1
  service = {
    environment = "production"
    name        = unrent_service.web.name
  }
}

# A component that probes a verified domain of the organisation.
resource "unrent_status_component" "api" {
  name     = "Public API"
  position = 2
  probe = {
    host = "api.example.com"
    path = "/healthz"
  }
}
```

## Schema

### Required

- `name` (String)

### Optional

- `description` (String)
- `position` (Number)
- `probe` (Attributes)
  - `probe.host` 
  - `probe.path` 
- `service` (Attributes)
  - `service.environment` 
  - `service.name` 

### Read-Only

- `id` (String)
- `state` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `description` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `name` | Terraform |
| `position` | Terraform when set; left as it is (the console's or the default) when not |
| `probe` | Terraform |
| `service` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_status_component.example cmp_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_status_component.example
  identity = {
    id = "…"
  }
}
```
