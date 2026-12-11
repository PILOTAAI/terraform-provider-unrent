---
page_title: "unrent_database_drill Action - unrent"
subcategory: ""
description: |-
  Runs a restore drill of a database into scratch now (RPO evidence) and waits for the job (Terraform 1.14 or later); the schedule is `unrent_database.drill_schedule`.
---

# unrent_database_drill (Action)

Runs a restore drill of a database into scratch now (RPO evidence) and waits for the job (Terraform 1.14 or later); the schedule is `unrent_database.drill_schedule`. Held for approval where policy requires it; the provider waits for the passkey and never approves. OpenTofu and scripts: `unrent db drill <env>/<database>`.

## Example Usage

```terraform
# Terraform 1.14 or later: terraform apply -invoke=action.unrent_database_drill.shop (OpenTofu: unrent db drill production/shop)
action "unrent_database_drill" "shop" {
  config {
    environment = "production"
    database    = "shop"
  }
}
```

## Schema

### Required

- `database` (String)
- `environment` (String)

