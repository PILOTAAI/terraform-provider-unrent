---
page_title: "unrent_service List Resource - unrent"
subcategory: ""
description: |-
  Every service (`terraform query`, Terraform 1.14 or later), as `unrent_service` imports it.
---

# unrent_service (List Resource)

Every service (`terraform query`, Terraform 1.14 or later), as `unrent_service` imports it. OpenTofu: `unrent export`.

## Example Usage

```terraform
# terraform query -generate-config-out=services.tf (Terraform 1.14 or later; OpenTofu: unrent export)
list "unrent_service" "production" {
  provider         = unrent
  include_resource = true
  config {
    environment = "production"
  }
}
```

## Schema

### Optional

- `environment` (String) Only this environment's objects (default: every environment the token can read).

