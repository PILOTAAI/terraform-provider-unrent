---
page_title: "unrent_deployment_reconciliation Resource - unrent"
subcategory: ""
description: |-
  One-shot request to resume a partial image rollout, or record a single-service activation whose acknowledgement was lost.
---

# unrent_deployment_reconciliation (Resource)

One-shot request to resume a partial image rollout, or record a single-service activation whose acknowledgement was lost. Rollouts require fresh trusted runtime reports for every changed placement; a lost activation requires its verified late receipt and a newer trusted runtime report matching the frozen intent. No job is replayed. Needs an organisation admin and the `deploy` scope. Destroy only forgets this request; it never changes or rolls back the release.

## Example Usage

```terraform
resource "unrent_deployment_reconciliation" "recover" {
  deployment_id = "dep_0123456789abcdef0123"
}
```

## Schema

### Required

- `deployment_id` (String)

### Read-Only

- `id` (String)
- `rollout_state` (String) Fleet rollout state after reconciliation; `not_applicable` for a single-service lost-acknowledgement reconciliation.
- `state` (String) Deployment state after the reconciliation request.

## Who owns each field

| Field | Owner |
|---|---|
| `deployment_id` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `rollout_state` | Unrent (read-only: set by the platform, shown in the console) |
| `state` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_deployment_reconciliation.example <deployment_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_deployment_reconciliation.example
  identity = {
    deployment_id = "…"
  }
}
```
