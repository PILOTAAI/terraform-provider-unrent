resource "unrent_environment" "production" {
  name       = "production"
  project_id = unrent_project.shop.id
  tier       = "production" # changing to or from production waits for an admin's passkey in the console
  label      = "Live"
  approvals  = 1
}

# A staging environment cloned from production: services and plain variables, never domains or protection.
resource "unrent_environment" "staging" {
  name       = "staging"
  project_id = unrent_project.shop.id
  tier       = "staging"
  clone_from = unrent_environment.production.name
}
