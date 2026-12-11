# Requested by Terraform; it covers the failing test only once an approver approves it with a passkey in the console.
resource "unrent_compliance_exception" "legacy_redis" {
  control      = "CHG-04"
  test         = "t.chg.no_unmanaged"
  reason       = "Legacy Redis runs outside Unrent until the migration in January"
  compensating = "Bound to the private network only; its configuration is reviewed weekly"
  expires_at   = "2027-01-31T00:00:00Z"
}
