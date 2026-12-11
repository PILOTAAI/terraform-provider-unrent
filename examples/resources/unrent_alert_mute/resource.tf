# Mute disk usage alerts on one server during a planned migration. Once until has passed the mute stays in the
# state as ended (active = false); a later until replaces it.
resource "unrent_alert_mute" "migration" {
  rule      = "disk_usage"
  server_id = "agt_0123456789abcdef"
  until     = "2026-12-01T08:00:00Z"
}
