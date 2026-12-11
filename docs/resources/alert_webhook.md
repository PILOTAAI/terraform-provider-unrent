---
page_title: "unrent_alert_webhook Resource - unrent"
subcategory: ""
description: |-
  A signed webhook that receives the organisation's alert notifications (fired, acknowledged, resolved, …; the alert rules themselves are fixed by design), and optionally `subprocessors.changed` notices.
---

# unrent_alert_webhook (Resource)

A signed webhook that receives the organisation's alert notifications (fired, acknowledged, resolved, …; the alert rules themselves are fixed by design), and optionally `subprocessors.changed` notices. Every delivery carries `x-unrent-signature: sha256=<hex HMAC-SHA256(secret, raw body)>`. The URL and the signing secret are write-only (Terraform/OpenTofu ≥ 1.11): kept by Unrent only encrypted, never in the plan or the state, never returned. Every change sends both again, in place (the id stays); change `secrets_version` to send a new URL or secret. At most 10 per organisation. Needs an org admin.

## Example Usage

```terraform
variable "alert_webhook_url" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "alert_webhook_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

# The URL and the signing secret are write-only: Unrent keeps them encrypted, they never reach the state.
# The receiver checks x-unrent-signature: sha256=<hex HMAC-SHA256(secret, raw body)> with the same secret.
resource "unrent_alert_webhook" "oncall" {
  url_wo          = var.alert_webhook_url
  secret_wo       = var.alert_webhook_secret
  secrets_version = "1" # change it to send a new URL or secret
  subprocessors   = true
}
```

## Schema

### Required

- `secret_wo` (String, Sensitive, Write-only: never stored in the plan or state) The signing secret (write-only): 32 to 256 printable characters without spaces, at least 8 of them distinct. Give the receiver the same value, e.g. from your secret manager or an ephemeral `random_password`.
- `url_wo` (String, Sensitive, Write-only: never stored in the plan or state) The destination (write-only): `https://` on port 443, a DNS name that resolves only to public addresses (checked when it is sent and before every delivery; redirects are never followed).

### Optional

- `alerts` (Bool) Takes alert notifications (default `true`).
- `secrets_version` (String) Change it to send a new `url_wo` or `secret_wo` (any other change sends them too). After an import, set it so the configuration's URL and secret replace the ones Unrent holds.
- `subprocessors` (Bool) Takes `subprocessors.changed` notices (default `false`). A webhook takes at least one of the two.

### Read-Only

- `id` (String) `whk_…`
- `url_display` (String) The destination as Unrent shows it: its origin and the last 4 characters of its path.

## Who owns each field

| Field | Owner |
|---|---|
| `alerts` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `secret_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `secrets_version` | Terraform |
| `subprocessors` | Terraform when set; left as it is (the console's or the default) when not |
| `url_display` | Unrent (read-only: set by the platform, shown in the console) |
| `url_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_alert_webhook.example whk_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_alert_webhook.example
  identity = {
    id = "…"
  }
}
```
