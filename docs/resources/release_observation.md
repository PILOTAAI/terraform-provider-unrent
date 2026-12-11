---
page_title: "unrent_release_observation Resource - unrent"
subcategory: ""
description: |-
  Submit a customer-signed observation for a frozen release intent.
---

# unrent_release_observation (Resource)

Submit a customer-signed observation for a frozen release intent. The API verifies the signature, trusted issuer, deployment scope, policy revision, freshness, sequence and coverage. Evidence is append-only: destroy only forgets this Terraform declaration. Needs the `deploy` scope. The signed payload is stored in Terraform state and is marked sensitive.

## Example Usage

```terraform
variable "signed_release_observation_json" {
  type        = string
  sensitive   = true
  description = "Customer-signed observation JSON produced by the trusted evidence collector."
}

resource "unrent_release_observation" "security_scan" {
  environment      = "production"
  deployment_id    = "dep_0123456789abcdef0123"
  observation_json = var.signed_release_observation_json
}
```

## Schema

### Required

- `deployment_id` (String)
- `environment` (String)
- `observation_json` (String, Sensitive)

### Read-Only

- `digest` (String) Content digest assigned by Unrent to the verified immutable observation.
- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `deployment_id` | Terraform |
| `digest` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `observation_json` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

Not supported: importing would require the original customer-signed payload. Keep it in configuration and apply it to the matching deployment.
