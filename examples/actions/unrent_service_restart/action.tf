# Terraform 1.14 or later: terraform apply -invoke=action.unrent_service_restart.web (OpenTofu: unrent restart production/web)
action "unrent_service_restart" "web" {
  config {
    environment = "production"
    service     = "web"
  }
}
