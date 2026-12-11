---
page_title: "unrent_databases Data Source - unrent"
subcategory: ""
description: |-
  The organisation's managed databases (by environment, then name), or those of one `environment`: engine, version, state, where backups go, backup health and the services linked to each.
---

# unrent_databases (Data Source)

The organisation's managed databases (by environment, then name), or those of one `environment`: engine, version, state, where backups go, backup health and the services linked to each. Never a connection detail or a credential. Manage one with `unrent_database`.

## Example Usage

```terraform
data "unrent_databases" "all" {}

output "databases_backed_up_on_the_server_only" {
  value = [for d in data.unrent_databases.all.databases : d.id if !d.offsite]
}
```

## Schema

### Optional

- `environment` (String) Only the databases of this environment.

### Read-Only

- `databases` (Attributes)
  - `databases.created_at` RFC 3339.
  - `databases.engine` `postgres`, `mysql`, `mariadb`, `valkey`, …
  - `databases.environment` 
  - `databases.error` Why its creation failed; null otherwise.
  - `databases.health` Backup health: `ok`, `late`, `failing` or `unknown`.
  - `databases.health_reason` Why it is not `ok`; null when it is.
  - `databases.id` `<environment>/<name>` (the import id of `unrent_database`).
  - `databases.last_backup_at` The last verified backup (RFC 3339); null before the first.
  - `databases.links` The services of its environment linked to it.
  - `databases.memory_mb` 
  - `databases.name` 
  - `databases.offsite` Its backups leave the server (an S3 storage target).
  - `databases.server_id` The server it runs on (`agt_…`).
  - `databases.state` e.g. `creating`, `ready`, `failed`, `deleting`.
  - `databases.storage_id` Where its backups go: `local` or a storage target's id.
  - `databases.version` 
