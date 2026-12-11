---
page_title: "unrent_database_link Resource - unrent"
subcategory: ""
description: |-
  Links a database to a service on the same server: its connection (the password sealed to that server) becomes the service's variables.
---

# unrent_database_link (Resource)

Links a database to a service on the same server: its connection (the password sealed to that server) becomes the service's variables. With `apply` (default) the service is reconfigured at once.

## Example Usage

```terraform
# Sets the database's connection variables on the service (DATABASE_URL, …) and applies them.
resource "unrent_database_link" "web_db" {
  environment = "production"
  database    = unrent_database.shop.name
  service     = unrent_service.web.name
  apply       = true
}
```

## Schema

### Required

- `database` (String)
- `environment` (String)
- `service` (String)

### Optional

- `apply` (Bool)
- `pooled` (Bool) Through the database's pooler on the service's server (`unrent_database_pooler`): adds `PGPOOLHOST`, `PGPOOLPORT`, `DATABASE_POOL_URL` and `DATABASE_DIRECT_URL`; `DATABASE_URL` stays direct (docs/postgres.md §13).

### Read-Only

- `id` (String)
- `names` (List[String]) The variables the link set.

## Who owns each field

| Field | Owner |
|---|---|
| `apply` | Terraform when set; left as it is (the console's or the default) when not |
| `database` | Terraform |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `names` | Unrent (read-only: set by the platform, shown in the console) |
| `pooled` | Terraform when set; left as it is (the console's or the default) when not |
| `service` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- With `apply`, the new config version is applied under the environment's approval floor (`unrent_environment.approvals`).

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_database_link.example <environment>/<database>/<service>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_database_link.example
  identity = {
    database = "…"
    environment = "…"
    service = "…"
  }
}
```
