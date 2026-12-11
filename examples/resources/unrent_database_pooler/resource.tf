# A PgBouncer pooler for the database on its own server (pool.shop:6432, TLS, the app role's own password), and a
# service linked through it: DATABASE_POOL_URL beside the direct DATABASE_URL (migrations keep the direct one).
resource "unrent_database_pooler" "shop" {
  environment = "production"
  database    = unrent_database.shop.name
  server_id   = unrent_database.shop.server_id
  mode        = "transaction"
  pool_size   = 20
}

resource "unrent_database_link" "web_pooled" {
  environment = "production"
  database    = unrent_database_pooler.shop.database
  service     = unrent_service.web.name
  pooled      = true
}
