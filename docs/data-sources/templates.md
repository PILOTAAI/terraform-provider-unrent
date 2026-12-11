---
page_title: "unrent_templates Data Source - unrent"
subcategory: ""
description: |-
  The template catalog: the published apps Unrent deploys as a stack (their services, databases and generated secrets), optionally found by words (`query`) or `category`.
---

# unrent_templates (Data Source)

The template catalog: the published apps Unrent deploys as a stack (their services, databases and generated secrets), optionally found by words (`query`) or `category`. Read one with `unrent_template`.

## Example Usage

```terraform
data "unrent_templates" "analytics" {
  category = "analytics"
}

output "analytics_apps" {
  value = { for t in data.unrent_templates.analytics.templates : t.id => t.name }
}
```

## Schema

### Optional

- `category` (String) Only templates of this category (see `categories`).
- `query` (String) Words to find in the name, description, tags or category.

### Read-Only

- `categories` (Attributes) The categories with published templates (whatever the filters).
  - `categories.count` 
  - `categories.id` 
  - `categories.label` 
- `digest` (String) The catalog's digest (changes with any template).
- `templates` (Attributes)
  - `templates.category` 
  - `templates.databases` The managed databases it creates.
  - `templates.description` 
  - `templates.disk_mb` The disk it needs; null when the template does not say.
  - `templates.id` 
  - `templates.memory_mb` The memory the stack needs.
  - `templates.name` 
  - `templates.status` `published` (the catalog lists only those).
  - `templates.tags` 
  - `templates.version` The template's version (each pin bump is one).
  - `templates.website` 
