---
page_title: "unrent_database_control_record Data Source - unrent"
subcategory: ""
description: |-
  One tenant-scoped database control-plane record as its complete, closed JSON contract.
---

# unrent_database_control_record (Data Source)

One tenant-scoped database control-plane record as its complete, closed JSON contract. An id in another organisation is not found.

## Example Usage

```terraform
data "unrent_database_control_record" "site" {
  record_kind = "site"
  id          = "site_aaaaaaaaaaaaaaaaaaaa"
}
```

## Schema

### Required

- `id` (String)
- `record_kind` (String)

### Read-Only

- `document_json` (String) The complete record. Decode with `jsondecode()`; it never contains a credential or a raw signed job payload.
