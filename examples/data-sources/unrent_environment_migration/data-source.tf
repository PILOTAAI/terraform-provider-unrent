data "unrent_environment_migration" "pilot" {
  environment  = "production"
  migration_id = "pilot-1"
}

output "migration_source_held" {
  value = data.unrent_environment_migration.pilot.source_held
}
