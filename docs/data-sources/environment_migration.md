---
page_title: "unrent_environment_migration Data Source - unrent"
subcategory: ""
description: |-
  Read an existing server migration workflow.
---

# unrent_environment_migration (Data Source)

Read an existing server migration workflow. Refresh reports status and holds without advancing the migration. Use the scoped HTTP API or CLI for explicit passkey-approved operations.

## Example Usage

```terraform
data "unrent_environment_migration" "pilot" {
  environment  = "production"
  migration_id = "pilot-1"
}

output "migration_source_held" {
  value = data.unrent_environment_migration.pilot.source_held
}
```

## Schema

### Required

- `environment` (String) Unrent environment.
- `migration_id` (String) Exact migration ID.

### Read-Only

- `first_target_attempt_recorded` (Bool) Whether the first target attempt has been recorded.
- `reconciliation_required` (Bool) Whether signed reconciliation is required.
- `revision` (Number) Current workflow revision.
- `source_held` (Bool) Whether the source hold is still active.
- `status` (String) Current workflow status.
