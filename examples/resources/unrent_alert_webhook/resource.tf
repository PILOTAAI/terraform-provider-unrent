variable "alert_webhook_url" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "alert_webhook_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

# The URL and the signing secret are write-only: Unrent keeps them encrypted, they never reach the state.
# The receiver checks x-unrent-signature: sha256=<hex HMAC-SHA256(secret, raw body)> with the same secret.
resource "unrent_alert_webhook" "oncall" {
  url_wo          = var.alert_webhook_url
  secret_wo       = var.alert_webhook_secret
  secrets_version = "1" # change it to send a new URL or secret
  subprocessors   = true
}
