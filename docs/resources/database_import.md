---
page_title: "unrent_database_import Resource - unrent"
subcategory: ""
description: |-
  Imports a database from a provider into an Unrent database, with no dump: into Postgres from Neon, Supabase, Vercel, AWS, Google Cloud, Azure or any Postgres; into MySQL or MariaDB from AWS RDS or Aurora, Google Cloud SQL, Azure or any MySQL or MariaDB; into Valkey or Redis from Upstash, Redis Cloud, Azure Cache for Redis or any Redis, Valkey or KeyDB reachable over TLS (chosen by `keys` patterns): the database's server connects to the source, copies one consistent snapshot of the chosen schemas and tables into a separate copy and verifies every table.
---

# unrent_database_import (Resource)

Imports a database from a provider into an Unrent database, with no dump: into Postgres from Neon, Supabase, Vercel, AWS, Google Cloud, Azure or any Postgres; into MySQL or MariaDB from AWS RDS or Aurora, Google Cloud SQL, Azure or any MySQL or MariaDB; into Valkey or Redis from Upstash, Redis Cloud, Azure Cache for Redis or any Redis, Valkey or KeyDB reachable over TLS (chosen by `keys` patterns): the database's server connects to the source, copies one consistent snapshot of the chosen schemas and tables into a separate copy and verifies every table. With `make_live` the copy then replaces the database (an approver signs with a passkey; it can be rolled back in the console for 7 days). With `write = "add"` (Postgres) the copy is added to the database's data instead: rehearsed on a clone first (`inserted`, `updated` and `kept` say what it would do), then, with `make_live`, added in one transaction. The source is only read. The password is write-only: sealed to the database's server, never in the plan or the state. Any change but `make_live` starts a new import. Deleting the resource cancels an import that is not live; a live one stays. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "neon_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Copies the public and billing schemas from Neon (leaving the audit log out) into a separate copy of "shop",
# verifies every table, then makes it live: an approver signs that step with a passkey in the console.
resource "unrent_database_import" "from_neon" {
  environment     = "production"
  database        = "shop"
  source_provider = "neon"
  host            = "ep-cool-rain-123456.eu-central-1.aws.neon.tech"
  source_database = "app"
  user            = "unrent_reader"
  password_wo     = var.neon_password
  schemas         = ["public", "billing"]
  exclude         = ["public.audit_log"]
  make_live       = true
}
```

## Schema

### Required

- `database` (String) The Unrent database (Postgres, MySQL, MariaDB, Valkey or Redis) to fill; its engine decides the source's (MariaDB sources fill MySQL-family databases too; Redis, Valkey and KeyDB sources fill Valkey and Redis databases).
- `environment` (String)
- `host` (String) The source's host name (not an IP address: its certificate names the host). Neon: the direct host, without `-pooler`; Supabase: the Session pooler; Vercel: the host of `DATABASE_URL_UNPOOLED`.
- `password_wo` (String, Sensitive, Write-only: never stored in the plan or state) Write-only (Terraform/OpenTofu ≥ 1.11); sealed to the database's server for this host, port and user.
- `source_database` (String) The source database's name; for a Redis source its number (`"0"` on most providers).
- `source_provider` (String)
- `user` (String) A user that can read every table (a read-only user is best); for a Redis source `default` unless the provider gave another.

### Optional

- `ca` (String) Who signed the source's certificate: `system` (a public CA; the default), `aws-rds`, `supabase` or `custom` (with `custom_ca`). Defaults by provider.
- `custom_ca` (String) PEM certificate(s) of the CA, with `ca = "custom"` (Google Cloud SQL or Memorystore: the instance's server CA; Redis Cloud: `redis_ca.pem`).
- `exclude` (List[String]) Leave these tables out (`schema.table`).
- `exclude_keys` (List[String]) A Redis source: leave out the keys matching these patterns (`tmp:*`).
- `keys` (List[String]) A Redis source: copy the keys matching these patterns (Redis globs such as `user:*`; `*`, the default, is every key).
- `make_live` (Bool) Replace the database with the verified copy (an approver signs with a passkey). Set it in a second apply after looking at the copy, or from the start.
- `network` (String) How the database's server reaches the source: `public` (over the internet, public addresses only; the default), `private` (a private network the server is part of, such as the same VPC or a peering: private addresses allowed, never loopback, link-local or a metadata address) or `ssh` (through the bastion in `ssh_host`). TLS to the source is verified end to end either way.
- `on_existing` (Map[String]) With `write = "add"`: for each `schema.table` the database already has, `append` (the default: rows whose key is already there are kept as they are), `upsert` (rows with the same primary key are updated) or `skip` (the table is left as it is).
- `plan_json` (String) The whole selection as JSON (`jsonencode({...})`): schemas, tables with `data`, `exclude_columns` and typed `where` conditions, `foreign_keys`, `policies`. Instead of `schemas`, `tables` and `exclude`.
- `port` (Number) The source's port: 5432 for Postgres, 3306 for MySQL and MariaDB, 6379 for Redis when not set (Azure Cache for Redis: 6380).
- `schemas` (List[String]) Copy every table of these schemas. With neither `schemas`, `tables` nor `plan_json`: every schema but the provider's own.
- `skip_policies` (Bool) Leave row-level security policies out (needed when they name roles this database lacks, such as Supabase's).
- `ssh_host` (String) With `network = "ssh"`: the bastion's public host name or IPv4 address.
- `ssh_port` (Number) With `network = "ssh"`: the bastion's SSH port.
- `ssh_user` (String) With `network = "ssh"`: the user the server signs in as on the bastion (`ec2-user`, `ubuntu`, …).
- `sync` (Bool) After the copy, keep it in sync with the source until `make_live`, so nothing written meanwhile is lost; the apply ends with `state = "syncing"`. Postgres 10+ sources follow by logical replication (logical replication on, a primary key on every table, no row filters); `make_live` catches up (10 minutes at most), compares every table's row count, carries sequences over and removes the slot at the source. MySQL and MariaDB sources follow by binary log replication (`binlog_format = ROW`, `binlog_row_image = FULL`, a user with `REPLICATION SLAVE` and `REPLICATION CLIENT`, a primary key on every table); `make_live` waits until the copy applied everything and compares counts. Redis sources follow keyspace notifications (`notify-keyspace-events` `KA`, or a user that may set it); `make_live` waits for a quiet moment and reconciles every key. Not with `write = "add"`.
- `tables` (List[String]) Copy these tables (`schema.table`).
- `ttl_hours` (Number) How long the copy waits to be made live (1–168).
- `write` (String) `replace` (the default): the copy replaces the database. `add` (Postgres databases): the copy is added to the database's data; a table it does not have is created, one it has follows `on_existing`.

### Read-Only

- `id` (String) The import (`si_…`).
- `inserted` (Number) With `write = "add"`: rows inserted (by the rehearsal until `make_live`, then by adding).
- `kept` (Number) With `write = "add"`: rows already there and kept as they were.
- `rows` (Number) Rows copied and verified (a Redis source: keys copied).
- `ssh_host_key` (String) With `network = "ssh"`: the bastion's host key fingerprint, pinned on first use.
- `ssh_public_key` (String) With `network = "ssh"`: the server's own key for this import, to add to the bastion user's `authorized_keys`. The first apply stops at `state = "check_failed"` with a warning until the key is there; add it (for example with your bastion's own resource) and apply again: the checks run again and the import goes on.
- `state` (String) copied, live, …
- `table_count` (Number)
- `updated` (Number) With `write = "add"`: rows updated (`upsert`).

## Who owns each field

| Field | Owner |
|---|---|
| `ca` | Terraform |
| `custom_ca` | Terraform |
| `database` | Terraform |
| `environment` | Terraform |
| `exclude` | Terraform |
| `exclude_keys` | Terraform |
| `host` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `inserted` | Unrent (read-only: set by the platform, shown in the console) |
| `kept` | Unrent (read-only: set by the platform, shown in the console) |
| `keys` | Terraform |
| `make_live` | Terraform when set; left as it is (the console's or the default) when not |
| `network` | Terraform when set; left as it is (the console's or the default) when not |
| `on_existing` | Terraform |
| `password_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `plan_json` | Terraform |
| `port` | Terraform when set; left as it is (the console's or the default) when not |
| `rows` | Unrent (read-only: set by the platform, shown in the console) |
| `schemas` | Terraform |
| `skip_policies` | Terraform when set; left as it is (the console's or the default) when not |
| `source_database` | Terraform |
| `source_provider` | Terraform |
| `ssh_host` | Terraform |
| `ssh_host_key` | Unrent (read-only: set by the platform, shown in the console) |
| `ssh_port` | Terraform when set; left as it is (the console's or the default) when not |
| `ssh_public_key` | Unrent (read-only: set by the platform, shown in the console) |
| `ssh_user` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `sync` | Terraform when set; left as it is (the console's or the default) when not |
| `table_count` | Unrent (read-only: set by the platform, shown in the console) |
| `tables` | Terraform |
| `ttl_hours` | Terraform when set; left as it is (the console's or the default) when not |
| `updated` | Unrent (read-only: set by the platform, shown in the console) |
| `user` | Terraform |
| `write` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- With `make_live` the copy then replaces the database (an approver signs with a passkey; it can be rolled back in the console for 7 days).
- `make_live`: Replace the database with the verified copy (an approver signs with a passkey).

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_database_import.example <environment>/<database>/<import_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_database_import.example
  identity = {
    database = "…"
    environment = "…"
    id = "…"
  }
}
```
