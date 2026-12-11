variable "neon_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Copies the public and billing schemas from Neon (leaving the audit log out) into a separate copy of "shop",
# verifies every table, then makes it live: an approver signs that step with a passkey in the console.
resource "unrent_database_import" "from_neon" {
  environment     = "production"
  database        = "shop"
  source_provider = "neon"
  host            = "ep-cool-rain-123456.eu-central-1.aws.neon.tech"
  source_database = "app"
  user            = "unrent_reader"
  password_wo     = var.neon_password
  schemas         = ["public", "billing"]
  exclude         = ["public.audit_log"]
  make_live       = true
}
