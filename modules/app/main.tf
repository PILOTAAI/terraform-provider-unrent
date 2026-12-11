# pilotaai/app/unrent (docs/terraform-v2.md §3.F): one app on Unrent — a service, its domains, its variables and,
# optionally, a database linked to it. Every approval the console asks for is still asked for: deleting the service or
# dropping the database waits for an approver's passkey, and the provider prints the page.

locals {
  database_name = var.database == null ? null : coalesce(var.database.name, replace(var.name, "-", "_"))
  has_variables = length(var.variables) > 0 || length(var.references) > 0 || var.secrets_version != null
}

resource "unrent_service" "this" {
  environment       = var.environment
  name              = var.name
  server_id         = var.server_id
  image             = var.image
  repository        = var.repository
  port              = var.port
  health_check_path = var.health_check_path
  memory_mb         = var.memory_mb
  replicas          = var.replicas
}

resource "unrent_domain" "this" {
  for_each    = toset(var.domains)
  environment = var.environment
  service     = unrent_service.this.name
  host        = each.value
  www         = var.www
}

resource "unrent_service_variables" "this" {
  count           = local.has_variables ? 1 : 0
  environment     = var.environment
  service         = unrent_service.this.name
  variables       = var.variables
  references      = var.references
  secrets_wo      = var.secrets
  secrets_version = var.secrets_version
}

resource "unrent_database" "this" {
  count       = var.database == null ? 0 : 1
  environment = var.environment
  name        = local.database_name
  server_id   = var.server_id
  engine      = var.database.engine
  version     = var.database.version
  storage_id  = var.database.storage_id
  memory_mb   = var.database.memory_mb
}

resource "unrent_database_link" "this" {
  count       = var.database == null ? 0 : 1
  environment = var.environment
  database    = unrent_database.this[0].name
  service     = unrent_service.this.name
  apply       = true
}
