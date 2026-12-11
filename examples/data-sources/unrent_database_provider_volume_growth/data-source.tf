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
