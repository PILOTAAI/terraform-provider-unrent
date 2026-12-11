---
page_title: "unrent_service_base_spec Resource - unrent"
subcategory: ""
description: |-
  The project-level base specification of one service.
---

# unrent_service_base_spec (Resource)

The project-level base specification of one service. Every environment without an override follows changes to this resource; environment and unrent.toml overrides remain in place. Removing the resource stops managing the base but does not mutate it, because a service always has a base. Needs a developer in the project; a change reaching production or protected build inputs needs an admin.

## Example Usage

```terraform
resource "unrent_service_base_spec" "web" {
  project_id = unrent_project.shop.id
  service    = "web"
  port       = 8080

  health = {
    type = "http"
    path = "/health"
  }

  memory_mb   = 512
  isolation   = "standard"
  watch_paths = ["src/**", "package.json"]
}
```

## Schema

### Required

- `health` (Attributes)
  - `health.path` 
  - `health.type` 
- `port` (Number)
- `project_id` (String)
- `service` (String)

### Optional

- `dockerfile` (String) The Dockerfile path; null lets the builder choose.
- `gpu` (Attributes) A GPU request (docs/gpu.md); every server of the service must have the GPUs, or the plan's apply says which has none. Applies at a deployment, as `isolation` does. Removed: no GPU.
  - `gpu.capabilities` Of `gpu`, `utility` and `compute`.
  - `gpu.count` `1`–`16`, or `all`.
  - `gpu.min_vram_mb` The least memory each GPU must have, in MiB.
- `isolation` (String)
- `memory_mb` (Number) The base memory limit in MiB; null means no limit.
- `root_dir` (String) The repository root directory; null means its root.
- `watch_paths` (List[String])

### Read-Only

- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `dockerfile` | Terraform when set; left as it is (the console's or the default) when not |
| `gpu` | Terraform |
| `health` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `isolation` | Terraform when set; left as it is (the console's or the default) when not |
| `memory_mb` | Terraform when set; left as it is (the console's or the default) when not |
| `port` | Terraform |
| `project_id` | Terraform |
| `root_dir` | Terraform when set; left as it is (the console's or the default) when not |
| `service` | Terraform |
| `watch_paths` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_service_base_spec.example <project_id>/<service>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_service_base_spec.example
  identity = {
    project_id = "…"
    service = "…"
  }
}
```
