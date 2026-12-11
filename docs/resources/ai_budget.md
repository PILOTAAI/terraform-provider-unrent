---
page_title: "unrent_ai_budget Resource - unrent"
subcategory: ""
description: |-
  The organisation's AI token budget (one per organisation), shared by every `unrent_ai_provider`: Ask AI is refused once the month's tokens are used, and one call may use at most `per_call_limit` tokens.
---

# unrent_ai_budget (Resource)

The organisation's AI token budget (one per organisation), shared by every `unrent_ai_provider`: Ask AI is refused once the month's tokens are used, and one call may use at most `per_call_limit` tokens. Needs an org admin. Destroying it puts the defaults back (2,000,000 a month, 60,000 a call).

## Example Usage

```terraform
resource "unrent_ai_budget" "this" {
  monthly_limit  = 5000000
  per_call_limit = 60000
}
```

## Schema

### Required

- `monthly_limit` (Number) Tokens a month, 10,000–1,000,000,000.
- `per_call_limit` (Number) Tokens one call may use, 4,000–200,000 (at most monthly_limit).

### Read-Only

- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `monthly_limit` | Terraform |
| `per_call_limit` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_ai_budget.example ai-budget
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_ai_budget.example
  identity = {
    id = "…"
  }
}
```
