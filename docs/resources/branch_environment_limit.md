---
page_title: "unrent_branch_environment_limit Resource - unrent"
subcategory: ""
description: |-
  The organisation-wide limit of open branch environments.
---

# unrent_branch_environment_limit (Resource)

The organisation-wide limit of open branch environments. It applies across every project; each project also has the fixed `per_project` ceiling. Existing environments keep running when the limit is lowered. Destroying this resource restores the default of 20. Needs an org admin and the `manage` scope.

## Example Usage

```terraform
resource "unrent_branch_environment_limit" "organisation" {
  max_open = 20
}
```

## Schema

### Optional

- `max_open` (Number) Open branch environments across the organisation (0 disables new ones; maximum 100).

### Read-Only

- `id` (String)
- `per_project` (Number) The platform's fixed per-project ceiling.

## Who owns each field

| Field | Owner |
|---|---|
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `max_open` | Terraform when set; left as it is (the console's or the default) when not |
| `per_project` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_branch_environment_limit.example branch-environment-limit
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_branch_environment_limit.example
  identity = {
    id = "…"
  }
}
```
