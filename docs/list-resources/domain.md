---
page_title: "unrent_domain List Resource - unrent"
subcategory: ""
description: |-
  Every custom domain (`terraform query`, Terraform 1.14 or later), as `unrent_domain` imports it; a `www.` host routed by its apex is part of the apex.
---

# unrent_domain (List Resource)

Every custom domain (`terraform query`, Terraform 1.14 or later), as `unrent_domain` imports it; a `www.` host routed by its apex is part of the apex. OpenTofu: `unrent export`.

## Example Usage

```terraform
# terraform query (Terraform 1.14 or later; OpenTofu: unrent export). A www. host routed by its apex is the apex's.
list "unrent_domain" "staging" {
  provider = unrent
  config {
    environment = "staging"
  }
}
```

## Schema

### Optional

- `environment` (String) Only this environment's objects (default: every environment the token can read).

