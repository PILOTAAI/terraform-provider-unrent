variable "datadog_api_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Production's logs to Datadog EU from every server. The key is sealed on this machine to each server and never
# reaches the state. Adding the drain is a policy job: the apply waits for an approver's passkey in the console.
resource "unrent_log_drain" "datadog" {
  name         = "Datadog EU"
  vendor       = "datadog"
  site         = "datadoghq.eu"
  environments = ["production"]
  key_wo       = var.datadog_api_key
  key_version  = "1" # change it to send a new key (a new drain replaces this one)

  lifecycle {
    create_before_destroy = true # keep shipping while a replacement is approved
  }
}

# A Loki on your own network, without a credential.
resource "unrent_log_drain" "loki" {
  name          = "Loki (office)"
  vendor        = "loki"
  url           = "http://10.0.0.5:3100"
  allow_private = true
  tenant        = "platform"
}
