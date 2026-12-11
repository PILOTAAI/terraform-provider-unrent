---
page_title: "unrent_postgres_ha_link Resource - unrent"
subcategory: ""
description: |-
  Links an `unrent_postgres_ha` cluster to a service that runs on one of its member servers: the connection that member's server sealed (the password never leaves it) becomes the service's variables (`PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`, `PGPASSWORD`, `DATABASE_URL`).
---

# unrent_postgres_ha_link (Resource)

Links an `unrent_postgres_ha` cluster to a service that runs on one of its member servers: the connection that member's server sealed (the password never leaves it) becomes the service's variables (`PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`, `PGPASSWORD`, `DATABASE_URL`). With `apply` (default) the service is reconfigured at once.

## Example Usage

```terraform
# A service on one of the cluster's servers receives the connection that server sealed, applied at once.
resource "unrent_postgres_ha_link" "orders_api" {
  environment = "production"
  cluster     = unrent_postgres_ha.orders.name
  service     = "api"
}
```

## Schema

### Required

- `cluster` (String) The cluster's name.
- `environment` (String)
- `service` (String)

### Optional

- `apply` (Bool)

### Read-Only

- `id` (String) `<environment>/<cluster>/<service>`.
- `names` (List[String]) The variables the link set.

## Who owns each field

| Field | Owner |
|---|---|
| `apply` | Terraform when set; left as it is (the console's or the default) when not |
| `cluster` | Terraform |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `names` | Unrent (read-only: set by the platform, shown in the console) |
| `service` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_postgres_ha_link.example <environment>/<cluster>/<service>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_postgres_ha_link.example
  identity = {
    cluster = "…"
    environment = "…"
    service = "…"
  }
}
```
