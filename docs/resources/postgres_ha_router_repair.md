---
page_title: "unrent_postgres_ha_router_repair Resource - unrent"
subcategory: ""
description: |-
  Request a PostgreSQL HA router repair and wait for separate member approvals and results.
---

# unrent_postgres_ha_router_repair (Resource)

Request a PostgreSQL HA router repair and wait for separate member approvals and results. If a running router leads the cluster, approve and perform a separate switchover in Unrent, then rerun apply. Removing this request leaves the cluster and routers in place.

## Example Usage

```terraform
resource "unrent_postgres_ha_router_repair" "orders" {
  environment = "production"
  database    = "orders"
  revision    = "maintenance-router-v3"
}
```

## Schema

### Required

- `database` (String) Name of the existing HA cluster in this environment.
- `environment` (String) Environment of the existing HA cluster.
- `revision` (String) Change this value to request another repair. Use a maintenance ticket or release identifier. The import marker is `imported`.

### Read-Only

- `id` (String) `<environment>/<database>`.

## Who owns each field

| Field | Owner |
|---|---|
| `database` | Terraform |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `revision` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Request a PostgreSQL HA router repair and wait for separate member approvals and results.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_postgres_ha_router_repair.example <environment>/<database>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_postgres_ha_router_repair.example
  identity = {
    database = "…"
    environment = "…"
  }
}
```
