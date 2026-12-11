---
page_title: "unrent_volume_drill Action - unrent"
subcategory: ""
description: |-
  Drill a restore of the latest existing app volume snapshot.
---

# unrent_volume_drill (Action)

Drill a restore of the latest existing app volume snapshot. Waits for any required passkey and job completion. Inspect volume restore evidence for the verification result. OpenTofu: unrent volumes drill <env>/<volume>.

## Example Usage

```terraform
# Terraform 1.14 or later: terraform apply -invoke=action.unrent_volume_drill.uploads (OpenTofu: unrent volumes drill production/uploads)
action "unrent_volume_drill" "uploads" {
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

