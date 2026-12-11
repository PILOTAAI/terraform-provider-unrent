# Production (only main reaches it, one approver for each deploy, a weekend freeze) and a staging clone of it.
terraform {
  required_providers {
    unrent = { source = "pilotaai/unrent" }
  }
}

provider "unrent" {}

resource "unrent_project" "shop" {
  name = "shop"
}

module "production" {
  # From the registry: source = "pilotaai/environment/unrent"
  source = "../.."

  name       = "production"
  project_id = unrent_project.shop.id
  tier       = "production" # waits for an admin's passkey in the console
  label      = "Live"
  approvals  = 1

  protection = {
    branches     = ["main"]
    images       = "approval"
    promote_from = ["staging"]
    freeze       = [{ start_cron = "0 18 * * 5", end_cron = "0 6 * * 1", timezone = "Europe/Berlin" }]
  }

  variables = { LOG_FORMAT = "json" }
}

module "staging" {
  source = "../.."

  name       = "staging"
  project_id = unrent_project.shop.id
  tier       = "staging"
  clone_from = module.production.name
}
