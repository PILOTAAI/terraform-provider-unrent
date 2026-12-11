---
page_title: "unrent_service_volumes Resource - unrent"
subcategory: ""
description: |-
  The complete set of app volumes mounted by a service on its next deploy.
---

# unrent_service_volumes (Resource)

The complete set of app volumes mounted by a service on its next deploy. Each volume must be ready, in the same environment and on the same server as the service. The resource owns all mounts: console changes appear as drift and the next apply restores this set. Destroying it clears every mount; it does not delete the volumes.

## Example Usage

```terraform
resource "unrent_volume" "files" {
  environment    = "production"
  name           = "files"
  server_id      = "agt_0000000000000000"
  storage_id     = "offsite"
  interval_hours = 6
}

resource "unrent_service_volumes" "web" {
  environment = "production"
  service     = "web"

  mounts = [{
    volume = unrent_volume.files.name
    path   = "/var/lib/app"
  }]
}
```

## Schema

### Required

- `environment` (String)
- `mounts` (Attributes) Up to eight mounts. Paths must be unique absolute app paths and cannot be system directories. An empty set clears all mounts.
  - `mounts.path` 
  - `mounts.volume` 
- `service` (String)

### Read-Only

- `id` (String) `<environment>/<service>`.

## Who owns each field

| Field | Owner |
|---|---|
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `mounts` | Terraform |
| `service` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_service_volumes.example <environment>/<service>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_service_volumes.example
  identity = {
    environment = "…"
    service = "…"
  }
}
```
