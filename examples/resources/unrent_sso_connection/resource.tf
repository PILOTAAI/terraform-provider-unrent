variable "okta_client_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Added disabled. An owner then passes a test sign-in in a browser (Settings → Single sign-on → Test),
# and enabled = true applies. A change to how sign-in works turns it off until it is tested again.
resource "unrent_sso_connection" "okta" {
  protocol              = "oidc"
  idp                   = "okta"
  name                  = "Okta"
  issuer                = "https://acme.okta.com"
  client_id             = "0oa1b2c3d4e5f6g7h8i9"
  client_secret_wo      = var.okta_client_secret
  client_secret_version = "1" # change it to send a new secret
  enabled               = false
}

# Register this redirect URI at the identity provider.
output "okta_redirect_uri" {
  value = unrent_sso_connection.okta.redirect_uri
}
