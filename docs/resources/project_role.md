---
page_title: "unrent_project_role Resource - unrent"
subcategory: ""
description: |-
  A member's role in one project (raises or lowers their org role there).
---

# unrent_project_role (Resource)

A member's role in one project (raises or lowers their org role there). Only for members whose org role is developer or viewer; owners and admins keep theirs everywhere. Needs admin in the project.

## Example Usage

```terraform
data "unrent_members" "all" {}

# Give one member developer rights in one project (owners and admins keep theirs everywhere).
resource "unrent_project_role" "alex_shop" {
  project_id = unrent_project.shop.id
  user_id    = one([for m in data.unrent_members.all.members : m.id if m.email == "alex@example.com"])
  role       = "developer" # admin, developer or viewer
}
```

## Schema

### Required

- `project_id` (String)
- `role` (String)
- `user_id` (String)

### Read-Only

- `id` (String) `<project_id>/<user_id>`

## Who owns each field

| Field | Owner |
|---|---|
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `project_id` | Terraform |
| `role` | Terraform |
| `user_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_project_role.example <project_id>/<user_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_project_role.example
  identity = {
    project_id = "…"
    user_id = "…"
  }
}
```
