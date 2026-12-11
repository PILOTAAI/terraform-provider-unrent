---
page_title: "unrent_service_config Data Source - unrent"
subcategory: ""
description: |-
  Every variable a service effectively gets, by name: its own, its environment's and its project's, the most specific winning, with where each comes from and which layers it hides.
---

# unrent_service_config (Data Source)

Every variable a service effectively gets, by name: its own, its environment's and its project's, the most specific winning, with where each comes from and which layers it hides. Values of plain variables and references only (for developers and up); a secret's value is never returned.

## Example Usage

```terraform
data "unrent_service_config" "web" {
  environment = "production"
  service     = "web"
}

# Where each effective variable comes from (service, environment or project).
output "web_variable_layers" {
  value = { for v in data.unrent_service_config.web.variables : v.name => v.from }
}
```

## Schema

### Required

- `environment` (String)
- `service` (String)

### Read-Only

- `applied_version` (Number) The config version the running service has; null before the first apply.
- `project_id` (String) The environment's project.
- `tier` (String) The environment's tier (it decides which project values apply).
- `variables` (Attributes)
  - `variables.from` The layer that wins: `service`, `environment` or `project`.
  - `variables.kind` `plain`, `secret` or `ref` (a secret manager reference).
  - `variables.name` 
  - `variables.shadows` The less specific layers it hides.
  - `variables.updated_at` RFC 3339.
  - `variables.updated_by` Who set it last.
  - `variables.value` The value of a plain variable or the reference; null for a secret, and for every variable when the token's role is below developer.
- `version` (Number) The service's current config version.
