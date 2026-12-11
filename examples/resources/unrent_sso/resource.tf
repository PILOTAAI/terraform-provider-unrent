# Needs an owner's token. The SCIM token is made on this machine and never stored.
ephemeral "unrent_scim_token" "okta" {}

resource "unrent_sso" "this" {
  domains              = ["acme.com"]
  breakglass_owner_ids = ["usr_0123456789abcdefghij"]
  jit                  = true
  default_role         = "viewer"
  role_mappings        = [{ group = "engineering", role = "developer" }]

  # Needs a verified domain, an enabled tested connection and a break-glass owner with a passkey.
  enforced = true

  scim_enabled  = true
  scim_token_wo = ephemeral.unrent_scim_token.okta.token
  scim_version  = "1" # change it (and the identity provider's version) to rotate
}

# Publish the TXT record that proves the domain (any DNS provider), e.g. Cloudflare:
#
# resource "cloudflare_dns_record" "sso" {
#   zone_id = var.zone_id
#   name    = "_unrent-challenge.acme.com"
#   type    = "TXT"
#   content = unrent_sso.this.verification_txt_value
#   ttl     = 300
# }
