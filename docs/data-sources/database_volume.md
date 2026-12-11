---
page_title: "unrent_database_volume Data Source - unrent"
subcategory: ""
description: |-
  Read the database server's encrypted-volume report.
---

# unrent_database_volume (Data Source)

Read the database server's encrypted-volume report. Schedule growth separately as passkey-approved maintenance.

## Example Usage

```terraform
data "unrent_database_volume" "orders" {
  environment = "production"
  database    = "orders"
}
```

## Schema

### Required

- `database` (String) Database name.
- `environment` (String) Environment name.

### Read-Only

- `disk_gb` (Number) Reported encrypted capacity in GiB. Null for a plain volume or an unknown capacity.
- `encrypted` (Bool) Whether the server reports an encrypted volume. Null while no report is available.
- `reported_at` (Number) Time of the last report, in milliseconds since the epoch.
