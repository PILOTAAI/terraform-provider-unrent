---
page_title: "unrent_deployments Data Source - unrent"
subcategory: ""
description: |-
  The newest deployments (at most 100, newest first), optionally of one `environment` and/or one `service`: deploys, builds, config applies, restarts, stops, starts, rollbacks and template deploys, with who asked and how each ended.
---

# unrent_deployments (Data Source)

The newest deployments (at most 100, newest first), optionally of one `environment` and/or one `service`: deploys, builds, config applies, restarts, stops, starts, rollbacks and template deploys, with who asked and how each ended.

## Example Usage

```terraform
data "unrent_deployments" "web" {
  environment = "production"
  service     = "web"
}

output "web_last_failed_deployment" {
  value = try([for d in data.unrent_deployments.web.deployments : d if d.state == "failed"][0], null)
}
```

## Schema

### Optional

- `environment` (String) Only deployments in this environment.
- `service` (String) Only deployments of services with this name.

### Read-Only

- `deployments` (Attributes)
  - `deployments.config_version` The config version it applied; null when none.
  - `deployments.created_at` RFC 3339.
  - `deployments.digest` The image digest it deployed; null until known.
  - `deployments.environment` 
  - `deployments.error` Why it failed; null otherwise.
  - `deployments.finished_at` RFC 3339; null while it runs.
  - `deployments.id` `dep_…`
  - `deployments.kind` `deploy`, `build`, `config`, `restart`, `stop`, `start`, `rollback` or `template`.
  - `deployments.requested_by` The name of the person or token that asked.
  - `deployments.service` 
  - `deployments.source` The image or commit it started from, when it records one.
  - `deployments.state` `pending_approval`, `pulling`, `building`, `deploying`, `succeeded`, `failed`, `cancelled`, …
