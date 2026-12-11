---
page_title: "unrent_database_residency_evaluation Data Source - unrent"
subcategory: ""
description: |-
  Fail-closed, environment-scoped residency, topology, recovery and independent-assurance evaluation for one database.
---

# unrent_database_residency_evaluation (Data Source)

Fail-closed, environment-scoped residency, topology, recovery and independent-assurance evaluation for one database.

## Example Usage

```terraform
data "unrent_database_residency_evaluation" "orders" {
  environment = "production"
  database    = "orders"
}
```

## Schema

### Required

- `database` (String)
- `environment` (String)

### Read-Only

- `result_json` (String) Canonical evaluation, checks, digest and claim_ready. Decode with `jsondecode()`.
