---
page_title: "unrent_database_pooler Resource - unrent"
subcategory: ""
description: |-
  A Postgres database's PgBouncer connection pooler on a server: `pool.<database>` on port 6432 of the environment network, TLS required, the app role's own password (SCRAM) through it.
---

# unrent_database_pooler (Resource)

A Postgres database's PgBouncer connection pooler on a server: `pool.<database>` on port 6432 of the environment network, TLS required, the app role's own password (SCRAM) through it. A write pool (`upstream = "primary"`) runs on the database's server, a read pool (`"replica"`) on its replica's. Link a service through it with `unrent_database_link.pooled`: it gets `DATABASE_POOL_URL` and `DATABASE_DIRECT_URL` beside the direct `DATABASE_URL` (keep migrations, `LISTEN` and advisory locks on the direct one). pool_size + reserve_pool_size of every pooler, five connections per direct link and ten reserved must fit the database's max_connections (the API refuses otherwise).

## Example Usage

```terraform
# A PgBouncer pooler for the database on its own server (pool.shop:6432, TLS, the app role's own password), and a
# service linked through it: DATABASE_POOL_URL beside the direct DATABASE_URL (migrations keep the direct one).
resource "unrent_database_pooler" "shop" {
  environment = "production"
  database    = unrent_database.shop.name
  server_id   = unrent_database.shop.server_id
  mode        = "transaction"
  pool_size   = 20
}

resource "unrent_database_link" "web_pooled" {
  environment = "production"
  database    = unrent_database_pooler.shop.database
  service     = unrent_service.web.name
  pooled      = true
}
```

## Schema

### Required

- `database` (String)
- `environment` (String)
- `server_id` (String) The server the pooler runs on: the database's (a write pool) or its replica's (a read pool).

### Optional

- `max_client_conn` (Number)
- `mode` (String) `transaction` (default) or `session`; `statement` is not offered.
- `pool_size` (Number)
- `reserve_pool_size` (Number)
- `upstream` (String)

### Read-Only

- `host` (String) The pooler's host on the environment network (`pool.<database>`).
- `id` (String)
- `port` (Number)

## Who owns each field

| Field | Owner |
|---|---|
| `database` | Terraform |
| `environment` | Terraform |
| `host` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `max_client_conn` | Terraform when set; left as it is (the console's or the default) when not |
| `mode` | Terraform when set; left as it is (the console's or the default) when not |
| `pool_size` | Terraform when set; left as it is (the console's or the default) when not |
| `port` | Unrent (read-only: set by the platform, shown in the console) |
| `reserve_pool_size` | Terraform when set; left as it is (the console's or the default) when not |
| `server_id` | Terraform |
| `upstream` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_database_pooler.example <environment>/<database>/<server_id>/<upstream>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_database_pooler.example
  identity = {
    database = "…"
    environment = "…"
    server_id = "…"
    upstream = "…"
  }
}
```
