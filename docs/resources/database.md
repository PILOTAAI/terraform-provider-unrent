---
page_title: "unrent_database Resource - unrent"
subcategory: ""
description: |-
  A database (Postgres, MySQL, MariaDB, Valkey, Redis, ClickHouse, Meilisearch, OpenSearch, NATS JetStream, RabbitMQ, MongoDB or DocumentDB (MongoDB-compatible); ClickHouse and OpenSearch need a server with at least 4 GB) on one server with verified backups to a storage target.
---

# unrent_database (Resource)

A database (Postgres, MySQL, MariaDB, Valkey, Redis, ClickHouse, Meilisearch, OpenSearch, NATS JetStream, RabbitMQ, MongoDB or DocumentDB (MongoDB-compatible); ClickHouse and OpenSearch need a server with at least 4 GB) on one server with verified backups to a storage target. Its password is generated on the server and sealed there: only connection names and plain values are visible. **Destroying it drops it**: a destructive job (after a final backup, unless waived) that waits for an approver's passkey; unlink every service first. Only the environment, name, server and engine replace it. A `version` change is a Postgres major upgrade in place: a rehearsal on a scratch copy, then a promote of that copy, which waits for an approver's passkey (the previous cluster is kept `keep_days`). A `storage_id` change moves the backups (a policy job: admin, then the approvers' passkeys; the server proves a backup there first). A `memory_mb` change takes a fresh verified backup, briefly recreates the container on the same data volume with its new tuning, verifies readiness and rolls back automatically on failure; remove an ordinary replica first. `backup_replicas`, `retention`, `drill_schedule` and `external_access` are managed only when set.

## Example Usage

```terraform
resource "unrent_database" "shop" {
  environment = "production"
  name        = "shop"
  server_id   = "agt_0123456789abcdefgh"
  engine      = "postgres"
  # A newer major later upgrades in place: a rehearsal, then a promote that waits for an approver's passkey.
  version    = "17"
  storage_id = unrent_storage_target.r2.target_id

  # Each of these is managed only when set; the policy ones wait for the approvers' passkeys.
  backup_replicas = ["b2"]
  retention       = { mode = "custom", keep_days = 30, keep_full = 10 }
  drill_schedule  = { schedule = "weekly", weekday = 0, hour = 3 }
  external_access = {
    enabled    = true
    port       = 15432
    allow_from = ["203.0.113.0/24"]
    access     = "read_only"
  }
}

# The connection (password sealed to the server) becomes the service's variables, applied at once.
resource "unrent_database_link" "shop_web" {
  environment = "production"
  database    = unrent_database.shop.name
  service     = "web"
}
```

## Schema

### Required

- `environment` (String)
- `name` (String)
- `server_id` (String)

### Optional

- `backup_replicas` (Set[String]) Up to three more storage targets of the server that receive a copy of every backup (an S3 `unrent_storage_target`, or an SFTP/WebDAV destination). Changing it is a policy job: admin, then the approvers' passkeys. An empty set stops copying; leaving the attribute out leaves the replicas as they are.
- `cache_persistence` (String) Valkey and Redis: `aof+rdb` (the default: AOF and the server's snapshots), `aof`, `rdb` or `none`. Changed in place, online, on the database and its replica; turning the append-only file off or dropping the last snapshots waits for an approver's passkey.
- `drill_schedule` (Attributes) The weekly restore drill the server runs on its own (a mutate job). Leaving it out leaves the schedule as it is.
  - `drill_schedule.hour` weekly: 0–23, UTC.
  - `drill_schedule.schedule` `default` (the server's slot), `weekly` (weekday and hour) or `off`.
  - `drill_schedule.weekday` weekly: 0 (Sunday) to 6.
- `engine` (String)
- `extensions` (Set[String]) Postgres: extensions made when the database is created: `pgvector`, and the contrib extensions `pg_trgm`, `btree_gist`, `btree_gin`, `cube`, `earthdistance` (with `cube`), `pgcrypto`, `citext`, `hstore`, `uuid-ossp`, `unaccent`, `fuzzystrmatch`, `ltree`, `intarray`, `tablefunc`. The database's own role creates every trusted one itself too (not `earthdistance` or `pgvector`). Changed in place: an added one is made (a protected environment's approval floor applies), a removed one is dropped with RESTRICT (destructive: an approver's passkey; it fails, dropping nothing, while an object depends on it). Terraform owns only what it declares: an extension added in the console, by the API, MCP, a plan or a template, or made by the app itself, is never dropped and is listed in `unmanaged_extensions`; declaring one that the database already has takes it over in place (nothing is made or dropped), and `terraform import` brings in none until they are declared. Read from the database: a requested extension that is gone (a restore to before its add) shows as a change, which the next apply makes again.
- `external_access` (Attributes) Reach the database from outside its environment, over TLS, on a port of its server, from listed networks only. A policy job (admin, then the approvers' passkeys). Writing this block with `enabled = true` is the acknowledgement the console asks for; the external user's password is revealed only in the console. `enabled = false` closes it; leaving the block out leaves it as it is.
  - `external_access.access` enabled: `read_only` or `read_write`.
  - `external_access.allow_from` enabled: 1–20 source networks in canonical CIDR form (`203.0.113.0/24`, `2001:db8::/32`), none inside another.
  - `external_access.enabled` 
  - `external_access.everyone_acknowledged` Required (true) when allow_from has `0.0.0.0/0` or `::/0`: every address on the internet may try to log in.
  - `external_access.port` enabled: the public port (not 22, 80 or 443).
- `final_backup` (String) On destroy: `take` a final backup first (default) or `waive` it.
- `keep_days` (Number) On destroy: days the data volume is kept (1–30).
- `maxmemory_policy` (String) Valkey and Redis: what happens at the memory limit: `noeviction` (the default: writes are refused, which queues need), `allkeys-lru`, `allkeys-lfu`, `allkeys-random`, `volatile-lru`, `volatile-lfu`, `volatile-random` or `volatile-ttl`. Changed in place, online; turning eviction on or widening it waits for an approver's passkey.
- `memory_mb` (Number)
- `preload_libraries` (Set[String]) Postgres: libraries loaded at start (`shared_preload_libraries`) from the allow list: `pg_stat_statements` (query statistics; create its extension in the console once it is loaded). Managed only when set; an empty set removes every library. A change restarts the database (seconds; a pooler holds its clients), its replica's server first, and a protected environment's approval floor applies. Not offered for `postgres-supabase` or a Patroni cluster.
- `retention` (Attributes) Which backups the server keeps. A policy job (admin, then the approvers' passkeys): it decides what the server deletes. Leaving it out leaves the retention as it is.
  - `retention.keep_days` custom: days of backups kept (1–3650).
  - `retention.keep_full` custom: full backups kept at least (2–100).
  - `retention.mode` `default` (the organisation's default), `custom` (keep_days and keep_full) or `off` (keep every backup).
- `storage_id` (String) Where backups go: `local` or an `unrent_storage_target` of the same server.
- `version` (String) The engine version (default: the newest Unrent supports).

### Read-Only

- `connection_values` (Map[String]) Plain connection values (host, port, database, user).
- `id` (String)
- `secret_names` (List[String]) Names of the sealed connection values (the password): link a service to receive them.
- `state` (String)
- `unmanaged_extensions` (Set[String]) Postgres: the database's extensions Terraform does not manage (added in the console, by the API, MCP, a plan, a template or a clone, or made by the app itself). Terraform never drops them; declaring one in `extensions` takes it over.

## Who owns each field

| Field | Owner |
|---|---|
| `backup_replicas` | Terraform |
| `cache_persistence` | Terraform |
| `connection_values` | Unrent (read-only: set by the platform, shown in the console) |
| `drill_schedule` | Terraform |
| `engine` | Terraform when set; left as it is (the console's or the default) when not |
| `environment` | Terraform |
| `extensions` | Terraform |
| `external_access` | Terraform |
| `final_backup` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `keep_days` | Terraform when set; left as it is (the console's or the default) when not |
| `maxmemory_policy` | Terraform |
| `memory_mb` | Terraform when set; left as it is (the console's or the default) when not |
| `name` | Terraform |
| `preload_libraries` | Terraform |
| `retention` | Terraform |
| `secret_names` | Unrent (read-only: set by the platform, shown in the console) |
| `server_id` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `storage_id` | Terraform when set; left as it is (the console's or the default) when not |
| `unmanaged_extensions` | Unrent (read-only: set by the platform, shown in the console) |
| `version` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- **Destroying it drops it**: a destructive job (after a final backup, unless waived) that waits for an approver's passkey; unlink every service first.
- A `version` change is a Postgres major upgrade in place: a rehearsal on a scratch copy, then a promote of that copy, which waits for an approver's passkey (the previous cluster is kept `keep_days`).
- A `storage_id` change moves the backups (a policy job: admin, then the approvers' passkeys; the server proves a backup there first).
- `backup_replicas`: Changing it is a policy job: admin, then the approvers' passkeys.
- `cache_persistence`: Changed in place, online, on the database and its replica; turning the append-only file off or dropping the last snapshots waits for an approver's passkey.
- `extensions`: Changed in place: an added one is made (a protected environment's approval floor applies), a removed one is dropped with RESTRICT (destructive: an approver's passkey; it fails, dropping nothing, while an object depends on it).
- `external_access`: A policy job (admin, then the approvers' passkeys).
- `maxmemory_policy`: Changed in place, online; turning eviction on or widening it waits for an approver's passkey.
- `preload_libraries`: A change restarts the database (seconds; a pooler holds its clients), its replica's server first, and a protected environment's approval floor applies.
- `retention`: A policy job (admin, then the approvers' passkeys): it decides what the server deletes.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_database.example <environment>/<name>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_database.example
  identity = {
    environment = "…"
    name = "…"
  }
}
```
