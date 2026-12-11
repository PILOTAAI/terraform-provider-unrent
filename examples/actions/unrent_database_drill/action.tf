# Terraform 1.14 or later: terraform apply -invoke=action.unrent_database_drill.shop (OpenTofu: unrent db drill production/shop)
action "unrent_database_drill" "shop" {
  config {
    environment = "production"
    database    = "shop"
  }
}
