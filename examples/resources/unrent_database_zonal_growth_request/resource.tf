# Stage a review for an existing dedicated data disk. Use a new key for a new review.
resource "unrent_database_zonal_growth_request" "orders" {
  provider_kind   = "azure"
  environment     = "production"
  database        = "orders"
  agent_id        = "agt_aaaaaaaaaaaaaaaaaaaa"
  volume_id       = "orders-data"
  size_gib        = 128
  idempotency_key = "orders-storage-20261202-v1"
}

output "orders_growth_approval" {
  value = unrent_database_zonal_growth_request.orders.approve_url
}
