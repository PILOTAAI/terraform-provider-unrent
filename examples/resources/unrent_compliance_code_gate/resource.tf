# A secret in the code or a High or Critical vulnerable dependency never deploys to production; static analysis is
# recorded.
resource "unrent_compliance_code_gate" "production" {
  environment             = "production"
  secret_scanning         = "block"
  dependency_scanning     = "block"
  dependency_min_severity = "high"
  static_analysis         = "report"
}
