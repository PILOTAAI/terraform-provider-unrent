# An existing encrypted database volume. Schedule maintenance before increasing disk_gb.
# Applying the increase waits for a passkey. Destroying this resource keeps the database and its backups.
resource "unrent_database_volume_growth" "orders" {
  environment = "production"
  database    = "orders"
  disk_gb     = 48
}
