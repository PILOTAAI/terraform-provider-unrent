---
page_title: "unrent_database List Resource - unrent"
subcategory: ""
description: |-
  Every database (`terraform query`, Terraform 1.14 or later), as `unrent_database` imports it.
---

# unrent_database (List Resource)

Every database (`terraform query`, Terraform 1.14 or later), as `unrent_database` imports it. OpenTofu: `unrent export`.

## Example Usage

```terraform
# terraform query (Terraform 1.14 or later; OpenTofu: unrent export). Every environment's databases.
list "unrent_database" "all" {
  provider = unrent
}
```

## Schema

### Optional

- `environment` (String) Only this environment's objects (default: every environment the token can read).

