---
page_title: "unrent_environment_templates Data Source - unrent"
subcategory: ""
description: |-
  A project's environment templates (oldest first): definition-only snapshots of an environment that new environments and sandboxes are made from.
---

# unrent_environment_templates (Data Source)

A project's environment templates (oldest first): definition-only snapshots of an environment that new environments and sandboxes are made from. Save one with `unrent_environment_template`.

## Example Usage

```terraform
data "unrent_environment_templates" "shop" {
  project_id = unrent_project.shop.id
}

output "shop_template_ids" {
  value = { for t in data.unrent_environment_templates.shop.templates : t.name => t.id }
}
```

## Schema

### Required

- `project_id` (String)

### Read-Only

- `templates` (Attributes)
  - `templates.created_at` RFC 3339.
  - `templates.created_by` Who saved it (`usr_…`).
  - `templates.databases` 
  - `templates.from_environment` The environment it was saved from; null when that is not recorded.
  - `templates.id` `etp_…`
  - `templates.name` 
  - `templates.secret_names` Names of the secrets an environment made from it needs (never a value).
  - `templates.services` 
