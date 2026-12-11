---
page_title: "unrent_project Data Source - unrent"
subcategory: ""
description: |-
  A project by id or by name (`Default` is the organisation's default project).
---

# unrent_project (Data Source)

A project by id or by name (`Default` is the organisation's default project).

## Example Usage

```terraform
# By name (or by id = "prj_…").
data "unrent_project" "shop" {
  name = "shop"
}

output "shop_environments" {
  value = data.unrent_project.shop.environments
}
```

## Schema

### Optional

- `id` (String)
- `name` (String)

### Read-Only

- `environments` (List[String])
