variable "registry_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

# The password is sealed on this machine to every server of the organisation; it never reaches the state.
# An image service pulls with it through registry_credential_id = unrent_registry_credential.acme.id.
resource "unrent_registry_credential" "acme" {
  registry            = unrent_registry_host.acme.host
  username            = "deploy"
  password_wo         = var.registry_password
  credentials_version = "1" # change it to send a new password
}
