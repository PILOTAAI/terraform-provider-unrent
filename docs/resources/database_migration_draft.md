---
page_title: "unrent_database_migration_draft Resource - unrent"
subcategory: ""
description: |-
  Record an immutable, credential-free database migration draft.
---

# unrent_database_migration_draft (Resource)

Record an immutable, credential-free database migration draft. An organisation administrator must apply the plan. Import by `dbm_…` ID. Apply records planning metadata, refresh reads the current phase, and removal retains the draft and all data.

## Example Usage

```terraform
resource "unrent_database_migration_draft" "orders" {
  id                = "dbm_aaaaaaaaaaaaaaaaaaaa"
  database          = "production/orders"
  target_database   = "recovery/orders"
  engine            = "postgres"
  source_site       = "site_aaaaaaaaaaaaaaaaaaaa"
  target_site       = "site_bbbbbbbbbbbbbbbbbbbb"
  residency_policy  = "dbp_cccccccccccccccccccc"
  protection_policy = "dpp_dddddddddddddddddddd"
}
```

## Schema

### Required

- `database` (String) Source database as `environment/name`.
- `engine` (String) Engine for both databases.
- `id` (String) A unique migration ID beginning with `dbm_` followed by 20 lowercase hexadecimal characters.
- `protection_policy` (String) Existing protection policy for the source.
- `residency_policy` (String) Existing policy covering both environments.
- `source_site` (String) Verified source site ID.
- `target_database` (String) Target database as `environment/name`.
- `target_site` (String) Verified target site ID.

### Read-Only

- `phase` (String) Current phase reported by the control plane.

## Who owns each field

| Field | Owner |
|---|---|
| `database` | Terraform |
| `engine` | Terraform |
| `id` | Terraform |
| `phase` | Unrent (read-only: set by the platform, shown in the console) |
| `protection_policy` | Terraform |
| `residency_policy` | Terraform |
| `source_site` | Terraform |
| `target_database` | Terraform |
| `target_site` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_database_migration_draft.example <dbm_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_database_migration_draft.example
  identity = {
    id = "…"
  }
}
```
