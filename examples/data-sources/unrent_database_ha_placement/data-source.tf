data "unrent_database_ha_placement" "orders" {
  environment      = "production"
  database         = "orders"
  topology_id      = "dbt_aaaaaaaaaaaaaaaaaaaa"
  postgres_version = "18"
  memory_mb        = 1024
  storage_id       = "sto_aaaaaaaaaaaaaaaaaaaa"
}
