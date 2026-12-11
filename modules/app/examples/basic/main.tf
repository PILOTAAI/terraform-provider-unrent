# A web app from an image on one server, on shop.example.com, with a Postgres database and a secret.
terraform {
  required_providers {
    unrent = { source = "pilotaai/unrent" }
  }
}

provider "unrent" {}

variable "stripe_key" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

data "unrent_servers" "all" {}

module "shop" {
  # From the registry: source = "pilotaai/app/unrent"
  source = "../.."

  environment       = "production"
  name              = "shop"
  server_id         = data.unrent_servers.all.servers[0].id
  image             = "ghcr.io/acme/shop:1.4.2"
  port              = 8080
  health_check_path = "/healthz"
  domains           = ["shop.example.com"]

  variables       = { LOG_LEVEL = "info" }
  secrets         = { STRIPE_KEY = var.stripe_key }
  secrets_version = "2026-11-21"

  database = { version = "17" }
}

output "dns" {
  value = module.shop.domain_records
}
