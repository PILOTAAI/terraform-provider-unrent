# Keep this server's logs for 90 days as daily archives in its tested off-site target, encrypted to the recovery
# kit (a policy job: the apply waits for an approver's passkey).
resource "unrent_log_settings" "web_1" {
  server_id      = "agt_0123456789abcdefgh"
  storage_id     = unrent_storage_target.r2.target_id
  retention_days = 90
}
