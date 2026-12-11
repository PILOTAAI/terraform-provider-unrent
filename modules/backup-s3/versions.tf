terraform {
  required_version = ">= 1.11.0"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.15.0"
    }
    unrent = {
      source = "pilotaai/unrent"
      # First provider with organisation-bound storage credential sealing.
      version = "0.2.0"
    }
  }
}
