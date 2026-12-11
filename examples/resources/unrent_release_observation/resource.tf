variable "signed_release_observation_json" {
  type        = string
  sensitive   = true
  description = "Customer-signed observation JSON produced by the trusted evidence collector."
}

resource "unrent_release_observation" "security_scan" {
  environment      = "production"
  deployment_id    = "dep_0123456789abcdef0123"
  observation_json = var.signed_release_observation_json
}
