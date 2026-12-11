---
page_title: "unrent_code_finding_decision Resource - unrent"
subcategory: ""
description: |-
  Record an admin's bounded, audited decision for one source security finding.
---

# unrent_code_finding_decision (Resource)

Record an admin's bounded, audited decision for one source security finding. `accept` requires a reason and RFC3339 expiry within 90 days; the server reopens it automatically at expiry. `reopen` clears an acceptance. Needs a human admin API token with `manage` scope; environment-bound CI tokens are refused. Destroy only forgets Terraform state and never changes the finding.

## Example Usage

```terraform
variable "security_finding_expires_at" {
  type        = string
  description = "An RFC3339 acceptance expiry no more than 90 days in the future. Keep it stable to avoid recreating the one-shot decision."
}

resource "unrent_code_finding_decision" "temporary_exception" {
  environment  = "production"
  service      = "web"
  fingerprint  = "sec:gitleaks:0123456789abcdef"
  decision     = "accept"
  reason       = "Mitigated by credential rotation; tracked in the security register."
  expires_at   = var.security_finding_expires_at
}
```

## Schema

### Required

- `decision` (String)
- `environment` (String)
- `fingerprint` (String)
- `service` (String)

### Optional

- `expires_at` (String)
- `reason` (String)

### Read-Only

- `accepted_until` (Number) Unix time in milliseconds; null when the decision is reopen or expired.
- `id` (String)
- `state` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `accepted_until` | Unrent (read-only: set by the platform, shown in the console) |
| `decision` | Terraform |
| `environment` | Terraform |
| `expires_at` | Terraform |
| `fingerprint` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `reason` | Terraform |
| `service` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

Not supported: decisions are one-shot audited actions and the API cannot reconstruct the original reason or expiry after import. Keep the decision in configuration and apply it with an admin token.
