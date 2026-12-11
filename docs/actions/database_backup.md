---
page_title: "unrent_database_backup Action - unrent"
subcategory: ""
description: |-
  Backs a database up now (verified in its bucket) and waits for the job (Terraform 1.14 or later).
---

# unrent_database_backup (Action)

Backs a database up now (verified in its bucket) and waits for the job (Terraform 1.14 or later). Held for approval where policy requires it; the provider waits for the passkey and never approves. OpenTofu and scripts: `unrent db backup <env>/<database>`.

## Example Usage

```terraform
# Terraform 1.14 or later: a backup before every schema migration this configuration releases.
# OpenTofu: unrent db backup production/shop
action "unrent_database_backup" "shop" {
  config {
    environment = "production"
    database    = "shop"
  }
}

resource "terraform_data" "migration" {
  input = "2026-11-21-add-orders-index"
  lifecycle {
    action_trigger {
      events  = [before_create, before_update]
      actions = [action.unrent_database_backup.shop]
    }
  }
}
```

## Schema

### Required

- `database` (String)
- `environment` (String)

