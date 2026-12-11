terraform {
  # Write-only attributes and ephemeral variables (the Hetzner API key, the Tailscale auth key) need OpenTofu or Terraform 1.11.
  required_version = ">= 1.11.0"
  required_providers {
    unrent = {
      source = "pilotaai/unrent"
      # cloud_connection, server and server_settings first ship in the expanded provider release.
      version = ">= 0.2.0"
    }
  }
}
