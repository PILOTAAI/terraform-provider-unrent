---
page_title: "unrent_database_route_change Data Source - unrent"
subcategory: ""
description: |-
  Read the state of an exact reviewed database route change.
---

# unrent_database_route_change (Data Source)

Read the state of an exact reviewed database route change. Use an Unrent administrator's read-scoped credential. Requests and passkey approvals happen separately in Unrent. Use `unrent_database_connection_reconciliation` to check whether traffic can use the resulting path.

## Example Usage

```terraform
data "unrent_database_route_change" "orders" {
  environment   = "production"
  database      = "orders"
  connection_id = "cni_aaaaaaaaaaaaaaaaaaaa"
  change_id     = "c85dbf17-4739-4074-8bd7-36b759bd7769"
  provider_kind = "azure"
}
```

## Schema

### Required

- `change_id` (String) UUID returned by the request.
- `connection_id` (String) Database connection intent ID.
- `database` (String) Database name in the environment.
- `environment` (String) Environment name.
- `provider_kind` (String) `aws`, `gcp`, or `azure`.

### Read-Only

- `state` (String) One of pending_approval, applying, applied, changed, unverified or expired.
