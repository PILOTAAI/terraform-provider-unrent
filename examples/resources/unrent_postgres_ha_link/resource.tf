# A service on one of the cluster's servers receives the connection that server sealed, applied at once.
resource "unrent_postgres_ha_link" "orders_api" {
  environment = "production"
  cluster     = unrent_postgres_ha.orders.name
  service     = "api"
}
