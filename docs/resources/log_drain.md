---
page_title: "unrent_log_drain Resource - unrent"
subcategory: ""
description: |-
  A log drain: the servers ship the redacted logs of their services (all, or those of `environments`) to Datadog, Grafana Loki, Better Stack, Axiom, New Relic, any OTLP/HTTP endpoint or a signed HTTPS webhook.
---

# unrent_log_drain (Resource)

A log drain: the servers ship the redacted logs of their services (all, or those of `environments`) to Datadog, Grafana Loki, Better Stack, Axiom, New Relic, any OTLP/HTTP endpoint or a signed HTTPS webhook. Creating it is one policy job per server, which waits for an approver's passkey (the provider prints the approval page). Needs an org admin. The credential (`key_wo`) is write-only: sealed on this machine to each server, never in the plan or the state, never returned. **Every change replaces the drain**: Unrent keeps a drain as it was created, so a new one is set (approved again) and the old one removed; add `lifecycle { create_before_destroy = true }` to keep shipping meanwhile. Bump `key_version` to send a new key. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "datadog_api_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Production's logs to Datadog EU from every server. The key is sealed on this machine to each server and never
# reaches the state. Adding the drain is a policy job: the apply waits for an approver's passkey in the console.
resource "unrent_log_drain" "datadog" {
  name         = "Datadog EU"
  vendor       = "datadog"
  site         = "datadoghq.eu"
  environments = ["production"]
  key_wo       = var.datadog_api_key
  key_version  = "1" # change it to send a new key (a new drain replaces this one)

  lifecycle {
    create_before_destroy = true # keep shipping while a replacement is approved
  }
}

# A Loki on your own network, without a credential.
resource "unrent_log_drain" "loki" {
  name          = "Loki (office)"
  vendor        = "loki"
  url           = "http://10.0.0.5:3100"
  allow_private = true
  tenant        = "platform"
}
```

## Schema

### Required

- `name` (String)
- `vendor` (String) `datadog`, `loki`, `betterstack`, `axiom`, `newrelic`, `otlp`, `webhook`.

### Optional

- `allow_private` (Bool) The endpoint is on your own network (private, loopback or CGNAT addresses, and plain http). Link-local addresses are never allowed.
- `dataset` (String) Axiom: the dataset.
- `environments` (Set[String]) Ship only these environments' logs (up to 16; needs admin in each of their projects). Empty: every environment.
- `header` (String) OTLP: the HTTP header that carries `key_wo` (default Authorization).
- `key_version` (String) Change it to send a new `key_wo` (a new drain replaces this one).
- `key_wo` (String, Sensitive, Write-only: never stored in the plan or state) The API key, token, password, header value or webhook signing secret (write-only, Terraform/OpenTofu ≥ 1.11): sealed to each server, never stored. Required for datadog, newrelic, axiom, betterstack and webhook.
- `server_ids` (Set[String]) The servers that ship to it (`agt_…`). Unset: every server of the organisation when it is created (a server enrolled later is not added).
- `site` (String) Datadog site (`datadoghq.eu`, …), New Relic region (`us`, `eu`, `jp`, `fedramp`) or Axiom edge (`us-east-1`, `eu-central-1`); those vendors only.
- `tenant` (String) Loki: the tenant (X-Scope-OrgID).
- `url` (String) The endpoint of a `loki`, `betterstack`, `otlp` or `webhook` drain: https (plain http only with `allow_private`), without credentials, query or fragment.
- `username` (String) Loki: the basic-auth user (`key_wo` is its password).

### Read-Only

- `id` (String) `ld_…`
- `server_states` (Map[String]) Each server's state: `set` once it ships, `pending_approval`, `configuring`, `failed`, …
- `target` (String) `host:port` the servers ship to (the only address added to their egress allow-list).

## Who owns each field

| Field | Owner |
|---|---|
| `allow_private` | Terraform when set; left as it is (the console's or the default) when not |
| `dataset` | Terraform |
| `environments` | Terraform when set; left as it is (the console's or the default) when not |
| `header` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `key_version` | Terraform |
| `key_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `name` | Terraform |
| `server_ids` | Terraform when set; left as it is (the console's or the default) when not |
| `server_states` | Unrent (read-only: set by the platform, shown in the console) |
| `site` | Terraform |
| `target` | Unrent (read-only: set by the platform, shown in the console) |
| `tenant` | Terraform |
| `url` | Terraform |
| `username` | Terraform |
| `vendor` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Creating it is one policy job per server, which waits for an approver's passkey (the provider prints the approval page).
- `server_states`: Each server's state: `set` once it ships, `pending_approval`, `configuring`, `failed`, …

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_log_drain.example ld_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_log_drain.example
  identity = {
    id = "…"
  }
}
```
