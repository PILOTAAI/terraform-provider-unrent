# pilotaai/environment/unrent (docs/terraform-v2.md §3.F): one environment with its deploy protection and its
# variables. Approvals stay where the console has them: a production tier waits for an admin's passkey, and the
# approval floor and protection are policy jobs approvers sign (the provider prints the page and waits).

locals {
  has_variables = length(var.variables) > 0 || length(var.references) > 0 || var.secrets_version != null
}

resource "unrent_environment" "this" {
  name        = var.name
  project_id  = var.project_id
  tier        = var.tier
  label       = var.label
  colour      = var.colour
  description = var.description
  approvals   = var.approvals
  clone_from  = var.clone_from
}

resource "unrent_environment_protection" "this" {
  count                 = var.protection == null ? 0 : 1
  environment           = unrent_environment.this.name
  branches              = var.protection.branches
  tags                  = var.protection.tags
  semver                = var.protection.semver
  images                = var.protection.images
  checks                = var.protection.checks
  promote_from          = var.protection.promote_from
  wait_timer_minutes    = var.protection.wait_timer_minutes
  bypass_approvals      = var.protection.bypass_approvals
  prevent_self_approval = var.protection.prevent_self_approval

  dynamic "freeze" {
    for_each = var.protection.freeze
    content {
      start_cron = freeze.value.start_cron
      end_cron   = freeze.value.end_cron
      timezone   = freeze.value.timezone
    }
  }
}

resource "unrent_variables" "this" {
  count           = local.has_variables ? 1 : 0
  scope           = "environment"
  environment     = unrent_environment.this.name
  variables       = var.variables
  references      = var.references
  secrets_wo      = var.secrets
  secrets_version = var.secrets_version
}
