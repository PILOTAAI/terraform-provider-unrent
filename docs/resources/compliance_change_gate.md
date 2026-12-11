---
page_title: "unrent_compliance_change_gate Resource - unrent"
subcategory: ""
description: |-
  An environment's production review gate (change control; one per environment).
---

# unrent_compliance_change_gate (Resource)

An environment's production review gate (change control; one per environment). With `reviewed`, a deploy needs a reviewed and approved change in the repository, or an emergency deploy that an approver signs with a passkey in the console. Turning it off in a production-tier environment opens a significant change to review (RSK-02). Destroying it puts the default back: reviewed for production-tier environments once compliance scope is set (unrent_compliance_settings), else off. Needs an admin of the environment's project and the `manage` scope (never a CI token); free on every plan.

## Example Usage

```terraform
# Production deploys need a reviewed and approved change (or an emergency deploy approved with a passkey).
resource "unrent_compliance_change_gate" "production" {
  environment    = "production"
  change_control = "reviewed"
}
```

## Schema

### Required

- `change_control` (String) `reviewed` (the gate is on) or `off`.
- `environment` (String)

### Read-Only

- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `change_control` | Terraform |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- With `reviewed`, a deploy needs a reviewed and approved change in the repository, or an emergency deploy that an approver signs with a passkey in the console.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_compliance_change_gate.example <environment>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_compliance_change_gate.example
  identity = {
    environment = "…"
  }
}
```
