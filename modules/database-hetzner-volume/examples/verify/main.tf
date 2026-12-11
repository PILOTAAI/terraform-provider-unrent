terraform {
  required_version = ">= 1.11.0"
}

variable "volume_id" {
  type = string
}

variable "server_id" {
  type = string
}

module "database_volume" {
  source = "../.."

  binding = {
    volume_id  = var.volume_id
    server_id  = var.server_id
    location   = "fsn1"
    env        = "production"
    database   = "orders"
    minimum_gb = 100
  }
}

output "observed_size_gb" {
  value = module.database_volume.observed_size_gb
}
