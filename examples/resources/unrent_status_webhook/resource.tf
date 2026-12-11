variable "status_webhook_url" {
  type      = string
  sensitive = true
}

variable "status_webhook_secret" {
  type      = string
  sensitive = true
}

resource "unrent_status_webhook" "operations" {
  url_wo          = var.status_webhook_url
  secret_wo       = var.status_webhook_secret
  secrets_version = "1"
}
