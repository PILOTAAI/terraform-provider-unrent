---
page_title: "unrent_customer_vex Data Source - unrent"
subcategory: ""
description: |-
  A service incarnation's passkey-registered customer OpenVEX issuers and immutable accepted document metadata.
---

# unrent_customer_vex (Data Source)

A service incarnation's passkey-registered customer OpenVEX issuers and immutable accepted document metadata. Use `jsondecode` to inspect the JSON. Terraform cannot register or revoke issuer keys.

## Example Usage

```terraform
data "unrent_customer_vex" "api_security" {
  environment = "production"
  service     = "api"
}

locals {
  registered_issuers = jsondecode(data.unrent_customer_vex.api_security.issuers_json).issuers
  accepted_assertions = jsondecode(data.unrent_customer_vex.api_security.documents_json).documents
}
```

## Schema

### Required

- `environment` (String)
- `service` (String)

### Read-Only

- `documents_json` (String) Accepted signed document IDs, digests and acceptance times.
- `issuers_json` (String) Issuer keys, exact scope and revocation status.
