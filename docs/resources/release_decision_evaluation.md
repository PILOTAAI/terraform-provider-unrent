---
page_title: "unrent_release_decision_evaluation Resource - unrent"
subcategory: ""
description: |-
  Evaluate the signed observations already submitted for an exact frozen release intent.
---

# unrent_release_decision_evaluation (Resource)

Evaluate the signed observations already submitted for an exact frozen release intent. The API verifies their issuer, scope, policy revision, freshness and sequence. An allow may resume a previously requested activation, still subject to its normal approval and agent gates. Needs the `deploy` scope. Destroy only forgets the evaluation.

## Example Usage

```terraform
resource "unrent_release_decision_evaluation" "web" {
  environment   = "production"
  deployment_id = "dep_0123456789abcdef0123"
}
```

## Schema

### Required

- `deployment_id` (String)
- `environment` (String)

### Read-Only

- `decisions_json` (String) JSON array of immutable per-placement decisions.
- `id` (String)
- `intent` (String) Digest of the deployment's immutable release intent.

## Who owns each field

| Field | Owner |
|---|---|
| `decisions_json` | Unrent (read-only: set by the platform, shown in the console) |
| `deployment_id` | Terraform |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `intent` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- An allow may resume a previously requested activation, still subject to its normal approval and agent gates.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_release_decision_evaluation.example <environment>/<deployment_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_release_decision_evaluation.example
  identity = {
    deployment_id = "…"
    environment = "…"
  }
}
```
