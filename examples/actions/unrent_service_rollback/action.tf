# Terraform 1.14 or later: terraform apply -invoke=action.unrent_service_rollback.web (OpenTofu: unrent rollback production/web)
action "unrent_service_rollback" "web" {
  config {
    environment = "production"
    service     = "web"
    # digest  = "sha256:…" # a release from the unrent_releases data source; default the previous one
  }
}
