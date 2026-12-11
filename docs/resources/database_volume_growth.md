---
page_title: "unrent_database_volume_growth Resource - unrent"
subcategory: ""
description: |-
  Manage the size of a database's existing encrypted volume.
---

# unrent_database_volume_growth (Resource)

Manage the size of a database's existing encrypted volume. Growth waits for a passkey and restarts the database during maintenance. Removing this resource keeps the database, volume and backups.

## Example Usage

```terraform
# An existing encrypted database volume. Schedule maintenance before increasing disk_gb.
# Applying the increase waits for a passkey. Destroying this resource keeps the database and its backups.
resource "unrent_database_volume_growth" "orders" {
  environment = "production"
  database    = "orders"
  disk_gb     = 48
}
```

## Schema

### Required

- `database` (String)
- `disk_gb` (Number) Desired encrypted capacity in GiB. Increase this value during a maintenance window.
- `environment` (String)

### Read-Only

- `id` (String) `<environment>/<database>`.

## Who owns each field

| Field | Owner |
|---|---|
| `database` | Terraform |
| `disk_gb` | Terraform |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |

Growth outside Terraform appears on refresh. If the reported size is larger than the configured size, update `disk_gb` to the reported value or a larger one. The plan refuses to shrink the volume.

### What needs approval

- Growth waits for a passkey and restarts the database during maintenance.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_database_volume_growth.example <environment>/<database>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_database_volume_growth.example
  identity = {
    database = "…"
    environment = "…"
  }
}
```
