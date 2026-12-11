# Two Hetzner servers through one connection: web-1 hardened, its web only through a Cloudflare Tunnel and SSH only
# through your tailnet; web-2 as it boots (Locked down: SSH off, the web open). Destroying either waits for an
# approver's passkey in the console.
terraform {
  required_providers {
    unrent = { source = "pilotaai/unrent" }
  }
}

provider "unrent" {}

variable "hcloud_api_key" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

variable "tailscale_auth_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

module "web_1" {
  # From the registry: source = "pilotaai/server-hetzner/unrent"
  source = "../.."

  name            = "web-1"
  connection_name = "Production project"
  api_key         = var.hcloud_api_key
  location        = "fsn1"
  server_type     = "cx23"

  settings = {
    mode           = "manage"                              # a policy job: waits for approvers' passkeys
    exposure       = { web = "closed", ssh = "tailscale" } # joining the tailnet is a policy job too
    hardening      = { allow_ports = [] }
    key_protection = { boot_binding = "none" }
  }
  tailscale_auth_key         = var.tailscale_auth_key
  tailscale_auth_key_version = "1"
}

module "web_2" {
  source = "../.."

  name          = "web-2"
  connection_id = module.web_1.connection_id
  location      = "nbg1"
}

output "servers" {
  value = { web_1 = module.web_1.server_id, web_2 = module.web_2.server_id }
}

output "monthly_price" {
  value = [module.web_1.monthly_price, module.web_2.monthly_price]
}
