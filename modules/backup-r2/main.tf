locals {
  prefix    = "unrent"
  target_id = "sto_${substr(sha256("r2/${var.account_id}/${var.jurisdiction}/${var.bucket_name}/${local.prefix}"), 0, 20)}"
  endpoint  = "https://${var.account_id}${var.jurisdiction == "default" ? "" : ".${var.jurisdiction}"}.r2.cloudflarestorage.com"
}

resource "cloudflare_r2_bucket" "archive" {
  account_id    = var.account_id
  name          = var.bucket_name
  jurisdiction  = var.jurisdiction
  storage_class = "Standard"

  lifecycle {
    prevent_destroy = true
  }
}

resource "unrent_storage_target" "archive" {
  for_each = var.server_ids

  server_id            = each.key
  target_id            = local.target_id
  storage_provider     = "r2"
  bucket               = cloudflare_r2_bucket.archive.name
  endpoint             = local.endpoint
  prefix               = local.prefix
  force_path_style     = true
  versioning           = "disabled"
  access_key_id_wo     = var.access_key_ids[each.key]
  secret_access_key_wo = var.secret_access_keys[each.key]
  credentials_version  = tostring(lookup(var.credential_generations, each.key, 0))
}
