# Sets the database's connection variables on the service (DATABASE_URL, …) and applies them.
resource "unrent_database_link" "web_db" {
  environment = "production"
  database    = unrent_database.shop.name
  service     = unrent_service.web.name
  apply       = true
}
