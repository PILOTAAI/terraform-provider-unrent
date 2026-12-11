---
page_title: "unrent_database_connection_reconciliation Data Source - unrent"
subcategory: ""
description: |-
  Pure connection-plan reconciliation.
---

# unrent_database_connection_reconciliation (Data Source)

Pure connection-plan reconciliation. It detects network overlap, missing evidence and digest drift without changing routes.

## Example Usage

```terraform
data "unrent_database_connection_reconciliation" "orders" {
  environment   = "production"
  database      = "orders"
  connection_id = "cni_aaaaaaaaaaaaaaaaaaaa"
}
```

## Schema

### Required

- `connection_id` (String)
- `database` (String)
- `environment` (String)

### Read-Only

- `result_json` (String) Canonical reconciliation, TCP reachability, pinned TLS server identity, selected candidate, blockers, drift and digest. Decode with `jsondecode()`.
