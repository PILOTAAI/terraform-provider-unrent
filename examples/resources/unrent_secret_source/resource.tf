variable "vault_secret_id" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

# Vault with AppRole sign-in, for production only. The credential is sealed on this machine to each server that
# serves production; every change waits for approvers' passkeys (the provider prints the approval page).
resource "unrent_secret_source" "vault" {
  name            = "vault"
  secret_provider = "vault"
  address         = "https://vault.example.com:8200"
  auth_method     = "approle"
  environments    = ["production"]
  credential_wo = {
    role_id   = "6a1e0c7d-role"
    secret_id = var.vault_secret_id
  }
  credential_version = "1" # change it to send a new credential
}

# Services reference secrets by path; each server fetches the value at start ({env} is the service's environment).
resource "unrent_variables" "production_refs" {
  scope       = "environment"
  environment = "production"
  references = {
    DATABASE_PASSWORD = "ref+${unrent_secret_source.vault.name}://secret/{env}/db#password"
  }
}
