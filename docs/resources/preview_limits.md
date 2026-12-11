---
page_title: "unrent_preview_limits Resource - unrent"
subcategory: ""
description: |-
  The organisation's preview limits (one per organisation): how many preview environments may be open at once and the memory of each preview service and of its build.
---

# unrent_preview_limits (Resource)

The organisation's preview limits (one per organisation): how many preview environments may be open at once and the memory of each preview service and of its build. The limits are the organisation's, for every project. Open previews keep running; the next build and deploy use the new limits. Destroying this resource puts the defaults back (5 open, 512 MiB, 1024 MiB). Needs an org admin and the `manage` scope.

## Example Usage

```terraform
# The organisation's previews: at most 3 open at once, each service with 1 GiB and its build with 2 GiB.
resource "unrent_preview_limits" "this" {
  max_open        = 3
  memory_mb       = 1024
  build_memory_mb = 2048
}
```

## Schema

### Optional

- `build_memory_mb` (Number) Memory of a preview's build, in MiB. Default 1024.
- `max_open` (Number) Open previews in the organisation (0: none). Default 5.
- `memory_mb` (Number) Memory of each preview service, in MiB. Default 512.

### Read-Only

- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `build_memory_mb` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `max_open` | Terraform when set; left as it is (the console's or the default) when not |
| `memory_mb` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_preview_limits.example preview-limits
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_preview_limits.example
  identity = {
    id = "…"
  }
}
```
