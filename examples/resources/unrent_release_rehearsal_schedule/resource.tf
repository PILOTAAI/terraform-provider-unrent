# Re-rehearse whatever release of "api" is live in production every Monday at 03:00 UTC.
# Each run still waits for its own passkey approval.
resource "unrent_release_rehearsal_schedule" "api_weekly" {
  environment  = "production"
  service      = "api"
  target_agent = "agt_0123456789abcdef"
  platform     = "linux/amd64"
  every        = "week"
  weekday_utc  = 1
  hour_utc     = 3
}
