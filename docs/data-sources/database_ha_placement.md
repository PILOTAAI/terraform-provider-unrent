---
page_title: "unrent_database_ha_placement Data Source - unrent"
subcategory: ""
description: |-
  Read a reviewable regional PostgreSQL placement for an existing planned topology.
---

# unrent_database_ha_placement (Data Source)

Read a reviewable regional PostgreSQL placement for an existing planned topology. Requires an organisation admin. Submit the reviewed generation and digest through the Console, CLI, HTTP API or MCP for passkey approval.

## Example Usage

```terraform
data "unrent_database_ha_placement" "orders" {
  environment      = "production"
  database         = "orders"
  topology_id      = "dbt_aaaaaaaaaaaaaaaaaaaa"
  postgres_version = "18"
  memory_mb        = 1024
  storage_id       = "sto_aaaaaaaaaaaaaaaaaaaa"
}
```

## Schema

### Required

- `database` (String)
- `environment` (String)
- `memory_mb` (Number)
- `postgres_version` (String)
- `storage_id` (String)
- `topology_id` (String)

### Optional

- `disk_gb` (Number) Encrypted expandable data disk (GiB) per member.

### Read-Only

- `result_json` (String) Plan digest, topology generation, expiry, member placements and archive. Decode with `jsondecode()`.
