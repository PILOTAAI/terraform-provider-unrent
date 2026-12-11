---
page_title: "unrent_database_provider_volume_growth Data Source - unrent"
subcategory: ""
description: |-
  Read the state of a passkey-reviewed native provider disk growth.
---

# unrent_database_provider_volume_growth (Data Source)

Read the state of a passkey-reviewed native provider disk growth. Use a read-scoped administrator token or an OIDC token for the exact environment. A postcondition can require applied capacity before a subsequent guest resize.

## Example Usage

```terraform
data "unrent_database_provider_volume_growth" "orders" {
  environment   = "production"
  database      = "orders"
  provider_kind = "azure"
  change_id     = "c85dbf17-4739-4074-8bd7-36b759bd7769"

  lifecycle {
    postcondition {
      condition     = self.state == "applied"
      error_message = "Wait for the provider to confirm the reviewed disk growth."
    }
  }
}
```

## Schema

### Required

- `change_id` (String) UUID of the reviewed growth.
- `database` (String) Database name.
- `environment` (String) Environment name.
- `provider_kind` (String) Cloud provider for the reviewed volume.

### Read-Only

- `state` (String) Current provider growth status. Applied signifies verified provider capacity.
