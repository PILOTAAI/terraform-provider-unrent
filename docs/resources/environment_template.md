---
page_title: "unrent_environment_template Resource - unrent"
subcategory: ""
description: |-
  A definition-only template saved from an environment of a project: services, databases, rules, variable names and plain values, placement hints (never a secret value).
---

# unrent_environment_template (Resource)

A definition-only template saved from an environment of a project: services, databases, rules, variable names and plain values, placement hints (never a secret value). A snapshot: changing `from_environment` or `name` saves a new one.

## Example Usage

```terraform
resource "unrent_environment_template" "base" {
  project_id       = unrent_project.shop.id
  name             = "base"
  from_environment = "staging"
}

# An environment made from it (create-time).
resource "unrent_environment" "qa" {
  name        = "qa"
  project_id  = unrent_project.shop.id
  template_id = unrent_environment_template.base.id
  tier        = "development"
  description = "QA"
}
```

## Schema

### Required

- `from_environment` (String) An environment of the project to snapshot.
- `name` (String)
- `project_id` (String)

### Read-Only

- `id` (String) `etp_…`
- `spec` (String) The snapshot as JSON.

## Who owns each field

| Field | Owner |
|---|---|
| `from_environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `name` | Terraform |
| `project_id` | Terraform |
| `spec` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_environment_template.example <project_id>/<template_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_environment_template.example
  identity = {
    id = "…"
    project_id = "…"
  }
}
```
