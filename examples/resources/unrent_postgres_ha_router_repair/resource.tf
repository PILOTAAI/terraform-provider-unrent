resource "unrent_postgres_ha_router_repair" "orders" {
  environment = "production"
  database    = "orders"
  revision    = "maintenance-router-v3"
}
