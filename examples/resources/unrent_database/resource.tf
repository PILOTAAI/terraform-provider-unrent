resource "unrent_database" "shop" {
  environment = "production"
  name        = "shop"
  server_id   = "agt_0123456789abcdefgh"
  engine      = "postgres"
  # A newer major later upgrades in place: a rehearsal, then a promote that waits for an approver's passkey.
  version    = "17"
  storage_id = unrent_storage_target.r2.target_id

  # Each of these is managed only when set; the policy ones wait for the approvers' passkeys.
  backup_replicas = ["b2"]
  retention       = { mode = "custom", keep_days = 30, keep_full = 10 }
  drill_schedule  = { schedule = "weekly", weekday = 0, hour = 3 }
  external_access = {
    enabled    = true
    port       = 15432
    allow_from = ["203.0.113.0/24"]
    access     = "read_only"
  }
}

# The connection (password sealed to the server) becomes the service's variables, applied at once.
resource "unrent_database_link" "shop_web" {
  environment = "production"
  database    = unrent_database.shop.name
  service     = "web"
}
