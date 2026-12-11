---
page_title: "unrent_database_migration_cutover Data Source - unrent"
subcategory: ""
description: |-
  Read the phases of a database cutover and its finalization using an administrator's read-scoped credential.
---

# unrent_database_migration_cutover (Data Source)

Read the phases of a database cutover and its finalization using an administrator's read-scoped credential. Use the migration runbook for requests and passkey approval.

## Example Usage

```terraform
data "unrent_database_migration_cutover" "orders" {
  environment  = "production"
  database     = "orders"
  migration_id = "dbm_aaaaaaaaaaaaaaaaaaaa"
}
```

## Schema

### Required

- `database` (String) Database name in the source environment.
- `environment` (String) Source environment name.
- `migration_id` (String) Exact migration intent ID.

### Read-Only

- `finalization_state` (String) Current finalization phase, or null before finalization is requested.
- `state` (String) Current cutover phase, such as ready, blocked, soak or rolled_back.
