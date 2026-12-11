---
page_title: "unrent_database_zonal_growth_request Resource - unrent"
subcategory: ""
description: |-
  Stage one irreversible resize review for a dedicated AWS, Azure, Google Cloud or Hetzner database data disk.
---

# unrent_database_zonal_growth_request (Resource)

Stage one irreversible resize review for a dedicated AWS, Azure, Google Cloud or Hetzner database data disk. A person approves it in Unrent. Refresh reads the saved result and removal only forgets the request.

## Example Usage

```terraform
# Stage a review for an existing dedicated data disk. Use a new key for a new review.
resource "unrent_database_zonal_growth_request" "orders" {
  provider_kind   = "azure"
  environment     = "production"
  database        = "orders"
  agent_id        = "agt_aaaaaaaaaaaaaaaaaaaa"
  volume_id       = "orders-data"
  size_gib        = 128
  idempotency_key = "orders-storage-20261202-v1"
}

output "orders_growth_approval" {
  value = unrent_database_zonal_growth_request.orders.approve_url
}
```

## Schema

### Required

- `agent_id` (String) Enrolled member holding the disk.
- `database` (String) Database name.
- `environment` (String) Environment containing the database.
- `idempotency_key` (String) Stable non-secret key for retries of this exact review.
- `provider_kind` (String) `aws`, `azure`, `gcp` or `hetzner`.
- `volume_id` (String) Existing provider data disk name or ID.

### Optional

- `size_gb` (Number) Requested GB for Hetzner Cloud Volumes.
- `size_gib` (Number) Requested GiB for AWS, Azure and Google Cloud.

### Read-Only

- `approve_url` (String) Console page for human review and passkey approval.
- `id` (String) UUID of the reviewed change.
- `state` (String) Provider change state. Applied means Unrent verified the requested provider capacity.

## Who owns each field

| Field | Owner |
|---|---|
| `agent_id` | Terraform |
| `approve_url` | Unrent (read-only: set by the platform, shown in the console) |
| `database` | Terraform |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `idempotency_key` | Terraform |
| `provider_kind` | Terraform |
| `size_gb` | Terraform |
| `size_gib` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `volume_id` | Terraform |

A saved review is immutable. Use a new idempotency key for a new request. Keep the original key when retrying or importing a review. Removing the resource keeps the review and disk. An unsigned review expires on its own.

### What needs approval

Use an administrator's Unrent token with `read` and `operate` scopes. Apply saves the review and returns `approve_url`. Open that URL, review the exact disk, and sign with a passkey. Refresh to read progress. Wait for `applied` before expanding the guest volume. A scoped GitHub Actions token can read a saved state through the data source.

## Import

```shell
tofu import unrent_database_zonal_growth_request.example <provider_kind>/<environment>/<database>/<id>/<idempotency_key>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_database_zonal_growth_request.example
  identity = {
    database = "…"
    environment = "…"
    id = "…"
    idempotency_key = "…"
    provider_kind = "…"
  }
}
```
