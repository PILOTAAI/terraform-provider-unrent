# Snapshots every 6 hours to an S3 target of the server, the SQLite file streamed with Litestream, and the snapshots
# copied to the server's disk too (a policy change: it waits for an approver's passkey).
resource "unrent_volume" "uploads" {
  environment    = "production"
  name           = "uploads"
  server_id      = "agt_0123456789abcdefgh"
  storage_id     = "offsite"
  interval_hours = 6
  sqlite         = ["app.db"]
  replicas       = ["local"]
}
