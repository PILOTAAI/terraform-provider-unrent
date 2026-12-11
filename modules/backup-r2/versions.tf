terraform {
  required_version = ">= 1.11.0"
  required_providers {
    cloudflare = {
      source  = "cloudflare/cloudflare"
      version = "5.29.0"
    }
    unrent = {
      source  = "pilotaai/unrent"
      version = "0.2.0"
    }
  }
}
