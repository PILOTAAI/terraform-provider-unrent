---
page_title: "unrent_status_webhook Resource - unrent"
subcategory: ""
description: |-
  A signed webhook that receives public status-page events.
---

# unrent_status_webhook (Resource)

A signed webhook that receives public status-page events. Every delivery carries an HMAC-SHA256 signature. The complete destination and signing secret are write-only (Terraform/OpenTofu ≥ 1.11), kept by Unrent only encrypted, and never returned. Change `secrets_version` to replace the webhook with new secret material. Needs an org admin.

## Example Usage

```terraform
variable "status_webhook_url" {
  type      = string
  sensitive = true
}

variable "status_webhook_secret" {
  type      = string
  sensitive = true
}

resource "unrent_status_webhook" "operations" {
  url_wo          = var.status_webhook_url
  secret_wo       = var.status_webhook_secret
  secrets_version = "1"
}
```

## Schema

### Required

- `secret_wo` (String, Sensitive, Write-only: never stored in the plan or state) The caller-chosen HMAC signing secret: 32–256 printable non-space characters, at least 8 distinct.
- `secrets_version` (String) Change this value whenever `url_wo` or `secret_wo` changes. The status webhook API intentionally has no in-place secret rotation, so this replaces it.
- `url_wo` (String, Sensitive, Write-only: never stored in the plan or state) The destination (write-only): HTTPS on port 443 and a DNS name resolving only to public addresses.

### Read-Only

- `created_at` (Number) Creation time in Unix milliseconds.
- `id` (String) `sub_…`
- `url_display` (String) The masked destination Unrent shows.

## Who owns each field

| Field | Owner |
|---|---|
| `created_at` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `secret_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `secrets_version` | Terraform |
| `url_display` | Unrent (read-only: set by the platform, shown in the console) |
| `url_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_status_webhook.example sub_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_status_webhook.example
  identity = {
    id = "…"
  }
}
```
