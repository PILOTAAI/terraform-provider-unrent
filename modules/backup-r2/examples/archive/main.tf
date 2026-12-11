terraform {
  required_version = ">= 1.11.0"
}

variable "server_ids" {
  type    = set(string)
  default = []
}

variable "access_key_ids" {
  type      = map(string)
  default   = {}
  sensitive = true
  ephemeral = true
}

variable "secret_access_keys" {
  type      = map(string)
  default   = {}
  sensitive = true
  ephemeral = true
}

module "orders_archive" {
  source = "../.."

  account_id         = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  bucket_name        = "orders-archive-example"
  jurisdiction       = "eu"
  server_ids         = var.server_ids
  access_key_ids     = var.access_key_ids
  secret_access_keys = var.secret_access_keys
}
