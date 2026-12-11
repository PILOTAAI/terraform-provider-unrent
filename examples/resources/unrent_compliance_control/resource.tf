# The platform lead owns risk exceptions, and an exception may last at most 30 days.
resource "unrent_compliance_control" "risk_exceptions" {
  control = "RSK-03"
  owner   = "usr_0123456789abcdefghij"
  thresholds = {
    max_days = 30
  }
}

# Out of scope, with the reason auditors read.
resource "unrent_compliance_control" "vendors" {
  control          = "VEN-01"
  excluded         = true
  exclusion_reason = "No third party processes customer data for this organisation"
}
