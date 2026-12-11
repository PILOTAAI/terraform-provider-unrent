variable "security_finding_expires_at" {
  type        = string
  description = "An RFC3339 acceptance expiry no more than 90 days in the future. Keep it stable to avoid recreating the one-shot decision."
}

resource "unrent_code_finding_decision" "temporary_exception" {
  environment  = "production"
  service      = "web"
  fingerprint  = "sec:gitleaks:0123456789abcdef"
  decision     = "accept"
  reason       = "Mitigated by credential rotation; tracked in the security register."
  expires_at   = var.security_finding_expires_at
}
