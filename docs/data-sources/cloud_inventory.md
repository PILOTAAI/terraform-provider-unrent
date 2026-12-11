---
page_title: "unrent_cloud_inventory Data Source - unrent"
subcategory: ""
description: |-
  Read one bounded page of the organisation's cloud connections or provisioned servers.
---

# unrent_cloud_inventory (Data Source)

Read one bounded page of the organisation's cloud connections or provisioned servers. Use the same organisation as the provider configuration.

## Example Usage

```terraform
data "unrent_cloud_inventory" "connections" {
  kind  = "connections"
  limit = 20
}
```

## Schema

### Required

- `kind` (String) The inventory to read: `connections` or `servers`.

### Optional

- `after` (String) The `next_after` cursor from a previous page of the same inventory.
- `limit` (Number) Maximum records, between 1 and 100. The API defaults to 50.

### Read-Only

- `next_after` (String) Cursor for the next page, or null when the inventory is exhausted.
- `records_json` (String) Inventory metadata in a JSON array. Setup details and provider errors are excluded. Use `jsondecode()` to read the page.
