---
page_title: "unrent_project Resource - unrent"
subcategory: ""
description: |-
  A project groups environments and carries per-project roles.
---

# unrent_project (Resource)

A project groups environments and carries per-project roles. Creating and archiving need an org admin. `terraform destroy` **archives** the project (Unrent keeps it for its audit trail); restore it in the console or import it again.

## Example Usage

```terraform
resource "unrent_project" "shop" {
  name = "shop"
}

# Destroying the project archives it: projects are kept for the audit trail.
```

## Schema

### Required

- `name` (String) 1–64 characters, unique in the organisation.

### Read-Only

- `environments` (List[String]) Environments in the project (manage them with `unrent_environment.project_id`).
- `id` (String) `prj_…`

## Who owns each field

| Field | Owner |
|---|---|
| `environments` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `name` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_project.example prj_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_project.example
  identity = {
    id = "…"
  }
}
```
