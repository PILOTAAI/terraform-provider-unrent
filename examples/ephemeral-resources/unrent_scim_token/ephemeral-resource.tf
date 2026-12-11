# A SCIM token made on this machine (32 random bytes), never stored in the plan or the state. Give the same value to
# Unrent and to the identity provider in the apply that changes the version; Unrent keeps only its SHA-256.
ephemeral "unrent_scim_token" "scim" {}

resource "unrent_sso" "scim_only" {
  scim_enabled  = true
  scim_token_wo = ephemeral.unrent_scim_token.scim.token
  scim_version  = "1"
}

# and in the identity provider's write-only attribute, gated by the same version, e.g.:
#
# resource "okta_app_..." "unrent" {
#   scim_token_wo         = ephemeral.unrent_scim_token.scim.token
#   scim_token_wo_version = 1
# }
