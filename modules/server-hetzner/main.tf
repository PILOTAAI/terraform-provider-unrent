# pilotaai/server-hetzner/unrent (docs/terraform-v2.md §3.F): one Hetzner Cloud server Unrent creates and enrols — the
# Hetzner connection (or an existing one), the server, and optionally its settings. Every approval the console asks
# for is still asked for: deleting the server waits for an approver's passkey, and raising the ceiling, the isolation
# exceptions, Tailscale and key protection are policy jobs approvers sign (the provider prints the page and waits; it
# never approves). The Hetzner API key and the Tailscale auth key are write-only: never in the plan or the state.

locals {
  connection_id = var.connection_id != null ? var.connection_id : unrent_cloud_connection.this[0].id
}

resource "unrent_cloud_connection" "this" {
  count           = var.connection_id == null ? 1 : 0
  cloud           = "hetzner"
  name            = var.connection_name
  api_key_wo      = var.api_key
  api_key_version = var.api_key_version
}

resource "unrent_server" "this" {
  connection_id  = local.connection_id
  name           = var.name
  location       = var.location
  server_type    = var.server_type
  image          = var.image
  ssh_public_key = var.ssh_public_key
  ssh            = var.ssh
  ssh_from       = var.ssh_from
  web            = var.web
}

resource "unrent_server_settings" "this" {
  count                      = var.settings == null ? 0 : 1
  server_id                  = unrent_server.this.agent_id
  mode                       = var.settings.mode
  isolation                  = var.settings.isolation
  exposure                   = var.settings.exposure
  hardening                  = var.settings.hardening
  key_protection             = var.settings.key_protection
  tailscale_auth_key_wo      = var.tailscale_auth_key
  tailscale_auth_key_version = var.tailscale_auth_key_version
}
