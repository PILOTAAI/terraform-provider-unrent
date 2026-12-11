# Terraform 1.14 or later: terraform apply -invoke=action.unrent_volume_drill.uploads (OpenTofu: unrent volumes drill production/uploads)
action "unrent_volume_drill" "uploads" {
  config {
    environment = "production"
    volume      = "uploads"
  }
}
