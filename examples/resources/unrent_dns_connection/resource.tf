variable "digitalocean_dns_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Unrent creates domains' records in example.com through this connection (unrent_domain.dns_connection_id) and gets
# wildcard certificates by DNS-01 there. The token is write-only: verified, sealed by Unrent, never in the state.
resource "unrent_dns_connection" "example_com" {
  dns_provider       = "digitalocean"
  zone_id            = "example.com"
  credential_wo      = { token = var.digitalocean_dns_token }
  credential_version = "1" # change it to connect again with a new token
  # A DigitalOcean token reaches every domain of its account: stored only once you accept that.
  acknowledge_project_scope = true
}

# Keyless (nothing secret stored): the first apply prints the one-time setup to run in Google Cloud and the
# connection id; set federated_connection_id to it and apply again.
resource "unrent_dns_connection" "gcloud" {
  dns_provider            = "gcloud"
  zone_id                 = "example-org" # the managed zone's name
  credential_wo           = { project_id = "acme-dns-1", project_number = "123456789012" }
  federated_connection_id = "dnc_0123456789abcdef0123"
}
