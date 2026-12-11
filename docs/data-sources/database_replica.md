---
page_title: "unrent_database_replica Data Source - unrent"
subcategory: ""
description: |-
  Read the enrolled database writer, standby and outstanding jobs.
---

# unrent_database_replica (Data Source)

Read the enrolled database writer, standby and outstanding jobs.

## Example Usage

```terraform
data "unrent_database_replica" "orders" {
  environment = "production"
  database    = "orders"
}

output "orders_writer" {
  value = jsondecode(data.unrent_database_replica.orders.result_json).primary_agent
}
```

## Schema

### Required

- `database` (String) The database's name inside the environment.
- `environment` (String) The database's environment.

### Read-Only

- `result_json` (String) Writer and replica status without credentials. Decode with `jsondecode()`.
