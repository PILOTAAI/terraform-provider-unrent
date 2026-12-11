# Terraform 1.14 or later: terraform apply -invoke=action.unrent_volume_backup.uploads (OpenTofu: unrent volumes backup production/uploads)
action "unrent_volume_backup" "uploads" {
  config {
    environment = "production"
    volume      = "uploads"
  }
}
