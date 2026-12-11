---
page_title: "unrent_environment_migration_review Resource - unrent"
subcategory: ""
description: |-
  Submit an exact migration revision for human passkey review.
---

# unrent_environment_migration_review (Resource)

Submit an exact migration revision for human passkey review. A pending review does not execute a migration effect. Destroy withdraws the pending review. Keep using the credential that submitted the review to read or withdraw it.

## Example Usage

```terraform
resource "unrent_environment_migration_review" "dispatch" {
  environment     = "production"
  migration_id    = "pilot-1"
  action          = "dispatch"
  revision        = 4
  idempotency_key = "pilot-1-dispatch-rev4"
}

output "migration_review_url" {
  value = unrent_environment_migration_review.dispatch.confirm_url
}
```

## Schema

### Required

- `action` (String) Operation to review: dispatch, pause or cancel.
- `environment` (String) Unrent environment.
- `idempotency_key` (String) Stable, non-secret key for this request. Use a fresh key for a new review.
- `migration_id` (String) Exact recorded migration ID.
- `revision` (Number) Workflow revision shown to the reviewer.

### Read-Only

- `confirm_url` (String) Console page for passkey confirmation.
- `expires_at` (String) Review expiry in RFC 3339.
- `id` (String) Review request ID.
- `state` (String) Recorded review state.

## Who owns each field

| Field | Owner |
|---|---|
| `action` | Terraform |
| `confirm_url` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `expires_at` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `idempotency_key` | Terraform |
| `migration_id` | Terraform |
| `revision` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Submit an exact migration revision for human passkey review.
- `confirm_url`: Console page for passkey confirmation.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_environment_migration_review.example <environment>/<migration_id>/<review_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_environment_migration_review.example
  identity = {
    environment = "…"
    id = "…"
    migration_id = "…"
  }
}
```
