# External access must be on for the database (console: Databases → External access). Each plan and apply asks for
# the password again and waits for an approver's passkey; nothing of it is stored in the plan or the state.
ephemeral "unrent_database_connection" "shop" {
  environment = "production"
  name        = unrent_database.shop.name
}

# Pass `url` to integrations that accept a database URL. It contains mandatory hostname and certificate
# verification plus the provider-managed short-lived CA path. For integrations configured from individual
# fields, use `ca_certificate` and require the equivalent of verify-full / VERIFY_IDENTITY.
#
# A write-only attribute is never stored:
#
# resource "unrent_service_variables" "reporting" {
#   environment = "production"
#   service     = "reporting"
#   secrets_wo  = { SHOP_DATABASE_URL = ephemeral.unrent_database_connection.shop.url }
# }
