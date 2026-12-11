---
page_title: "unrent_service_variables Resource - unrent"
subcategory: ""
description: |-
  Variables of a service that this configuration owns: plain values (compared on every refresh) and secrets (write-only: sealed to the service's server before they are sent, never in the plan or the state; bump `secrets_version` to send new values).
---

# unrent_service_variables (Resource)

Variables of a service that this configuration owns: plain values (compared on every refresh) and secrets (write-only: sealed to the service's server before they are sent, never in the plan or the state; bump `secrets_version` to send new values). Before anything is sealed, the server must have signed the key Unrent's API names for it (`app.secret`) with the signing key this resource pinned for it on first use (in its private state); an unsigned key is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it. Variables set elsewhere, such as a database link's, are left alone. With `apply` (default) every change is applied to the running service; in an environment with an approval floor that waits for a passkey.

## Example Usage

```terraform
variable "stripe_key" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

resource "unrent_service_variables" "web" {
  environment = "production"
  service     = "web"
  variables   = { LOG_LEVEL = "info", FEATURE_X = "on" }
  # Sealed to the service's server before it leaves this machine; bump secrets_version to send new values.
  secrets_wo      = { STRIPE_KEY = var.stripe_key }
  secrets_version = "2026-11-16"
  # A secret in a secret manager (unrent_secret_source): the server fetches it at start.
  references = { DB_PASSWORD = "ref+vault://secret/{env}/web#password" }
}
```

## Schema

### Required

- `environment` (String)
- `service` (String)

### Optional

- `apply` (Bool) Apply each change to the running service (config.apply), and wait for it.
- `override_file` (Bool) Change fields an `unrent.toml` sets anyway (the API's `override_file`: audited, and shown as drift until the file applies again). Without it, a change to such a field is refused at plan time (or at apply where it cannot be checked earlier), naming the file.
- `references` (Map[String]) References to secrets in the organisation's secret managers (`unrent_secret_source`), by name: `ref+<source>://<path>[#<key>]` (a path may hold `{env}`, the service's environment). Not secret: stored and shown as is; each server fetches the value at start and it never reaches Unrent's control plane. The source must exist and serve every environment the variable reaches (refer to the source's `name` so it is created first and removed last).
- `secrets_version` (String) Change it (e.g. a date or a counter) to send `secrets_wo` again. A managed secret deleted elsewhere shows as a change here.
- `secrets_wo` (Map[String], Sensitive, Write-only: never stored in the plan or state) Secret values by name (write-only, Terraform/OpenTofu ≥ 1.11): sealed to the service's server once it has signed its key. Sent when the names change or `secrets_version` changes.
- `variables` (Map[String]) Plain values by name.

### Read-Only

- `config_version` (Number) The service's config version after the last change.
- `id` (String)
- `secret_names` (List[String]) Every secret the service has (names only).

## Who owns each field

| Field | Owner |
|---|---|
| `apply` | Terraform when set; left as it is (the console's or the default) when not |
| `config_version` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `override_file` | Terraform (sends the audited override of fields an `unrent.toml` sets) |
| `references` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `secret_names` | Unrent (read-only: set by the platform, shown in the console) |
| `secrets_version` | Terraform |
| `secrets_wo` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `service` | Terraform |
| `variables` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |

**`unrent.toml`.** When the service's repository has an `unrent.toml` that sets one of these fields, the file wins: a change is refused at plan time, naming the file; `override_file = true` changes it anyway (audited, and shown as drift until the file applies again).

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- With `apply` (default) every change is applied to the running service; in an environment with an approval floor that waits for a passkey.
- With `apply`, the new config version is applied under the environment's approval floor (`unrent_environment.approvals`).

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_service_variables.example <environment>/<service>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_service_variables.example
  identity = {
    environment = "…"
    service = "…"
  }
}
```
