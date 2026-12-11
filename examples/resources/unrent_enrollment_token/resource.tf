# A one-time enrollment token kept in the state, for the user_data of a server Unrent did not create. Ordinary
# arguments such as hcloud_server.user_data refuse an ephemeral value, so this resource keeps the token (sensitive) in
# the state: it works once, within 15 minutes, only from `ip`, and the server joins pending until an admin confirms it
# with their passkey in the console. Where the cloud provider has a write-only user-data argument, or a remote-exec
# provisioner can run the installer, prefer the ephemeral unrent_enrollment_token: it is never stored.
variable "byo_reserved_ipv4" {
  type        = string
  description = "A reserved public IPv4 address the new server will use (e.g. hcloud_primary_ip.app.ip_address), so the token works only from it."
}

resource "unrent_enrollment_token" "app" {
  ip = var.byo_reserved_ipv4

  # Change a value to get a new token, and with it a new server (its user_data changes). A used or expired token
  # never replaces anything by itself.
  rotate = {
    server = "app-1"
  }
}

# With the Hetzner Cloud provider (hetznercloud/hcloud), the token goes straight into the server's user_data; the
# token expires 15 minutes after it is created, so create both in the same apply:
#
# resource "hcloud_primary_ip" "app" {
#   name          = "app"
#   type          = "ipv4"
#   datacenter    = "fsn1-dc14"
#   assignee_type = "server"
#   auto_delete   = false
# }
#
# resource "unrent_enrollment_token" "app" {
#   ip = hcloud_primary_ip.app.ip_address
# }
#
# resource "hcloud_server" "app" {
#   name        = "app"
#   server_type = "cx22"
#   image       = "ubuntu-24.04"
#   datacenter  = "fsn1-dc14"
#   user_data   = unrent_enrollment_token.app.user_data
#   public_net {
#     ipv4 = hcloud_primary_ip.app.id
#   }
# }

# The server then joins pending: an admin confirms it with their passkey at the page unrent_enrollment_token.app.confirm
# names. Once it has, the token's state reads used and join confirmed; the plan stays empty.
output "app_join" {
  value = unrent_enrollment_token.app.join
}
