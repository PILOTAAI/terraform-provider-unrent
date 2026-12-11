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
