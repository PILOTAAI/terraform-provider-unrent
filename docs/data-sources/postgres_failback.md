---
page_title: "unrent_postgres_failback Data Source - unrent"
subcategory: ""
description: |-
  Read PostgreSQL failback status for an exact forward promotion using an administrator's read-scoped credential.
---

# unrent_postgres_failback (Data Source)

Read PostgreSQL failback status for an exact forward promotion using an administrator's read-scoped credential. Refresh requires the promotion job ID to match the current failback record. Use the passkey-approved database runbook to prepare a reverse standby or cut over.

## Example Usage

```terraform
data "unrent_postgres_failback" "orders" {
  environment  = "production"
  database     = "orders"
  promotion_id = "job_01M8VPJWEQX5WNRYETT4F740T2"
}
```

## Schema

### Required

- `database` (String) Database name.
- `environment` (String) Database environment name.
- `promotion_id` (String) Exact forward promotion job ID.

### Read-Only

- `state` (String) Current failback phase, such as `available`, `creating`, `fenced` or `rolled_back`.
