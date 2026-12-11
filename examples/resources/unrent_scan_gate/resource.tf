# Production deploys wait for a scan of their image and are blocked by any fixable Critical finding or more than two
# fixable High ones, except one accepted until the end of January.
resource "unrent_scan_gate" "production" {
  environment  = "production"
  max_critical = 0
  max_high     = 2
  allow = [{
    vuln       = "CVE-2024-45337"
    reason     = "The SSH server package is not used by the app"
    expires_at = "2027-01-31T00:00:00Z"
  }]
}
