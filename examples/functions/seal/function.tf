# Seal a value to an age recipient for use outside Unrent (a file, a CI secret, another provider).
# Keep the key secret and stable, e.g. random_bytes (hashicorp/random) with length = 32: its base64 result.
variable "seal_key" {
  type      = string
  sensitive = true
}

variable "deploy_hook_secret" {
  type      = string
  sensitive = true
}

output "sealed_hook_secret" {
  value     = provider::unrent::seal("age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p", var.deploy_hook_secret, var.seal_key)
  sensitive = true
}
