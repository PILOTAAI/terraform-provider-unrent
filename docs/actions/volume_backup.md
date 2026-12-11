---
page_title: "unrent_volume_backup Action - unrent"
subcategory: ""
description: |-
  Create an app volume snapshot on its configured target.
---

# unrent_volume_backup (Action)

Create an app volume snapshot on its configured target. Waits for any required passkey and the job result. OpenTofu: unrent volumes backup <env>/<volume>.

## Example Usage

```terraform
# Terraform 1.14 or later: terraform apply -invoke=action.unrent_volume_backup.uploads (OpenTofu: unrent volumes backup production/uploads)
action "unrent_volume_backup" "uploads" {
  config {
    environment = "production"
    volume      = "uploads"
  }
}
```

## Schema

### Required

- `environment` (String)
- `volume` (String)

