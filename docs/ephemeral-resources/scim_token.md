---
page_title: "unrent_scim_token Ephemeral Resource - unrent"
subcategory: ""
description: |-
  A new SCIM token, made on this machine (32 random bytes) and never stored: not in the plan, not in the state, and not sent anywhere until a write-only attribute sends it.
---

# unrent_scim_token (Ephemeral Resource)

A new SCIM token, made on this machine (32 random bytes) and never stored: not in the plan, not in the state, and not sent anywhere until a write-only attribute sends it. Give it to `unrent_sso`'s `scim_token_wo` and to your identity provider's SCIM configuration in the same apply, both gated by the same version (`scim_version`); Unrent keeps only its SHA-256. A new value is made on every run, so only the run that changes the version uses it.

## Example Usage

```terraform
# A SCIM token made on this machine (32 random bytes), never stored in the plan or the state. Give the same value to
# Unrent and to the identity provider in the apply that changes the version; Unrent keeps only its SHA-256.
ephemeral "unrent_scim_token" "scim" {}

resource "unrent_sso" "scim_only" {
  scim_enabled  = true
  scim_token_wo = ephemeral.unrent_scim_token.scim.token
  scim_version  = "1"
}

# and in the identity provider's write-only attribute, gated by the same version, e.g.:
#
# resource "okta_app_..." "unrent" {
#   scim_token_wo         = ephemeral.unrent_scim_token.scim.token
#   scim_token_wo_version = 1
# }
```

## Schema

### Read-Only

- `hint` (String) Its last 4 characters (the hint the console shows).
- `token` (String, Sensitive) `unr_scim_` and 43 base64url characters.
