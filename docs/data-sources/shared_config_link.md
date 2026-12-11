---
page_title: "unrent_shared_config_link Data Source - unrent"
subcategory: ""
description: |-
  Assert an effective, published shared configuration link for a service.
---

# unrent_shared_config_link (Data Source)

Assert an effective, published shared configuration link for a service. The link is published through an authorized Unrent workflow. Terraform reads metadata and never receives values or ciphertext.

## Example Usage

```terraform
data "unrent_shared_config_link" "billing" {
  environment    = "production"
  service        = "web"
  group_id       = "cfggrp_0123456789abcdef0123456789abcdef"
  entry          = "PAYMENTS_TOKEN"
  alias          = "API_TOKEN"
  pinned_version = 4
}
```

## Schema

### Required

- `alias` (String) Effective runtime variable name.
- `entry` (String) Entry name in the group.
- `environment` (String) Service environment.
- `group_id` (String) Shared configuration group ID.
- `service` (String) Service name.

### Optional

- `pinned_version` (Number) Expected pinned group revision. Omit it to require a link tracking the published version.

### Read-Only

- `config_version` (Number) The service's desired configuration version.
- `kind` (String) Entry type: plain, secret or ref.
