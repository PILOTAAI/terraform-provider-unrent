resource "unrent_environment_migration_review" "dispatch" {
  environment     = "production"
  migration_id    = "pilot-1"
  action          = "dispatch"
  revision        = 4
  idempotency_key = "pilot-1-dispatch-rev4"
}

output "migration_review_url" {
  value = unrent_environment_migration_review.dispatch.confirm_url
}
