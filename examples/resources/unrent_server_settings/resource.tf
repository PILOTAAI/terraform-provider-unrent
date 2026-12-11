variable "tailscale_auth_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

# A server's settings, as its page in the console sets them. Raising the ceiling, the isolation exceptions,
# Tailscale and key protection are policy jobs: apply prints the approval page and waits for approvers' passkeys.
# Leave a block out to keep the server's own value; destroying this resource changes nothing on the server.
resource "unrent_server_settings" "web" {
  server_id = "agt_0123456789abcdefgh"
  mode      = "manage"

  isolation = {
    privileged_builder = false
    app_cloud_metadata = false
    gpu                = true
  }

  # Web only through a Cloudflare Tunnel, SSH only through your tailnet (the auth key is sealed to the server here).
  exposure = {
    web = "closed"
    ssh = "tailscale"
  }
  tailscale_auth_key_wo      = var.tailscale_auth_key
  tailscale_auth_key_version = "1"

  # The host follows the profile through hardening: a reviewed check, then the apply of that plan.
  hardening = {
    allow_ports = [8443]
  }

  key_protection = {
    boot_binding = "pcr7"
  }
}
