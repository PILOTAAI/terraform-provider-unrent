# Seal a value to an age recipient for use outside Unrent (a file, a CI secret, another provider's resource), with no
# key to keep: sealed once on this machine, and again only when value_version (or the recipient) changes. The value is
# write-only (Terraform / OpenTofu 1.11 or later): never in the plan or the state; only the ciphertext is stored.
variable "webhook_signing_secret" {
  type      = string
  sensitive = true
}

resource "unrent_sealed_value" "webhook" {
  recipient     = "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"
  value_wo      = var.webhook_signing_secret
  value_version = "1" # change it together with the secret to seal the new value
}

# ASCII-armored age: `age -d -i key.txt` opens it on the recipient's machine.
output "sealed_webhook_secret" {
  value = unrent_sealed_value.webhook.ciphertext
}
