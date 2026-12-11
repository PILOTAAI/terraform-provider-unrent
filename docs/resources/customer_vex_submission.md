---
page_title: "unrent_customer_vex_submission Resource - unrent"
subcategory: ""
description: |-
  Submit an issuer-signed customer OpenVEX envelope for the exact service incarnation.
---

# unrent_customer_vex_submission (Resource)

Submit an issuer-signed customer OpenVEX envelope for the exact service incarnation. An administrator must register the scoped issuer key through the passkey-protected console flow first. The API verifies issuer, key, signature and scope. The signed payload is marked sensitive and stored in Terraform state. Destroy only forgets local state; the accepted document is immutable.

## Example Usage

```terraform
variable "customer_openvex_envelope_json" {
  type        = string
  sensitive   = true
  description = "Issuer-signed OpenVEX envelope for the exact service incarnation."
}

resource "unrent_customer_vex_submission" "advisory" {
  environment  = "production"
  service      = "web"
  envelope_json = var.customer_openvex_envelope_json
}
```

## Schema

### Required

- `envelope_json` (String, Sensitive)
- `environment` (String)
- `service` (String)

### Read-Only

- `digest` (String)
- `document_id` (String)
- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `digest` | Unrent (read-only: set by the platform, shown in the console) |
| `document_id` | Unrent (read-only: set by the platform, shown in the console) |
| `envelope_json` | Terraform |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `service` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- An administrator must register the scoped issuer key through the passkey-protected console flow first.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

Not supported: importing would require the original issuer-signed envelope. Keep it in configuration and apply it to the matching service incarnation.
