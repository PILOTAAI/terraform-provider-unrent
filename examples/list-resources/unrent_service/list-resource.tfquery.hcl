# terraform query -generate-config-out=services.tf (Terraform 1.14 or later; OpenTofu: unrent export)
list "unrent_service" "production" {
  provider         = unrent
  include_resource = true
  config {
    environment = "production"
  }
}
