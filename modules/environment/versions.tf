terraform {
  # Write-only attributes and ephemeral variables (the environment's secrets) need OpenTofu or Terraform 1.11.
  required_version = ">= 1.11.0"
  required_providers {
    unrent = {
      source  = "pilotaai/unrent"
      version = ">= 0.2.0"
    }
  }
}
