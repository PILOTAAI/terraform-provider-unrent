# Production deploys need a reviewed and approved change (or an emergency deploy approved with a passkey).
resource "unrent_compliance_change_gate" "production" {
  environment    = "production"
  change_control = "reviewed"
}
