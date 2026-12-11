variable "customer_openvex_envelope_json" {
  type        = string
  sensitive   = true
  description = "Issuer-signed OpenVEX envelope for the exact service incarnation."
}

resource "unrent_customer_vex_submission" "advisory" {
  environment  = "production"
  service      = "web"
  envelope_json = var.customer_openvex_envelope_json
}
