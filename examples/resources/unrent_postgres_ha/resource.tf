# Three Postgres members with Patroni, one per server, backed up to the same tested bucket on all three.
# The grant waits for an approver's passkey (the approval page is in the apply's log).
resource "unrent_postgres_ha" "orders" {
  environment = "production"
  name        = "orders"
  server_ids  = ["agt_0123456789abcdefgh", "agt_1123456789abcdefgh", "agt_2123456789abcdefgh"]
  version     = "18"
  memory_mb   = 2048
  storage_id  = "offsite"
  synchronous = true
}
