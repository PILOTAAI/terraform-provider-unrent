---
page_title: "unrent_source_sarif Data Source - unrent"
subcategory: ""
description: |-
  A SARIF 2.1.0 export of current source findings last reported for a specific commit.
---

# unrent_source_sarif (Data Source)

A SARIF 2.1.0 export of current source findings last reported for a specific commit.

## Example Usage

```terraform
data "unrent_source_sarif" "current" {
  environment = "production"
  service     = "web"
  commit      = "0123456789abcdef0123456789abcdef01234567"
}
```

## Schema

### Required

- `commit` (String) The 40-character commit SHA.
- `environment` (String) The service's environment.
- `service` (String) The service name.

### Read-Only

- `sarif_json` (String) SARIF JSON. Reports contain advisory findings and carry a truncation marker when applicable.
