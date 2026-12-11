---
page_title: "parse_id function - unrent"
subcategory: ""
description: |-
  Split an import id into the attributes that name the resource
---

# function: parse_id

Splits the import id of an Unrent resource into the attributes of its identity, e.g. `provider::unrent::parse_id("unrent_service", "production/web")` is `{ environment = "production", name = "web" }`. Fails for an unknown resource type or an id of the wrong shape.

## Example Usage

```terraform
# Split an import id into the attributes that name the resource (its identity).
output "cron_parts" {
  # { environment = "production", service = "web", name = "nightly" }
  value = provider::unrent::parse_id("unrent_cron", "production/web/nightly")
}
```

## Signature

```text
parse_id(resource_type String, id String) Map[String]
```

## Arguments

1. `resource_type` (String) The resource type, e.g. `unrent_service`.
2. `id` (String) The import id, as `tofu import` takes it.
