---
page_title: "unrent_variables Resource - unrent"
subcategory: ""
description: |-
  A layer of variables this configuration owns: the project's (every environment of the project, a service's own variable wins) or one environment's.
---

# unrent_variables (Resource)

A layer of variables this configuration owns: the project's (every environment of the project, a service's own variable wins) or one environment's. Plain values are compared on every refresh; secrets are write-only, sealed here to each environment's key, never in the plan or the state (bump `secrets_version` to send new values). Before anything is sealed, each of those keys must be signed by a server that holds it (`env.key`), with the signing key this resource pinned for that server on first use (in its private state); a key no server signed is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it. Values an `unrent.toml` sets are refused (managed_by_file). Each service the layer reaches gets a new config version, applied under its own gates.

## Example Usage

```terraform
variable "sentry_dsn" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

# Every environment of the project (a service's own variable wins).
resource "unrent_variables" "shop" {
  scope      = "project"
  project_id = unrent_project.shop.id
  variables  = { LOG_FORMAT = "json" }
  # Sealed here to the key of each environment of the project that has one.
  secrets_wo      = { SENTRY_DSN = var.sentry_dsn }
  secrets_version = "2026-11-16"
}

# One environment's layer.
resource "unrent_variables" "staging" {
  scope       = "environment"
  environment = "staging"
  variables   = { FEATURE_FLAGS = "beta" }
}
```

## Schema

### Required

- `scope` (String)

### Optional

- `environment` (String) scope environment: the environment.
- `override_file` (Bool) Change fields an `unrent.toml` sets anyway (the API's `override_file`: audited, and shown as drift until the file applies again). Without it, a change to such a field is refused at plan time (or at apply where it cannot be checked earlier), naming the file.
- `project_id` (String) scope project: the project.
- `references` (Map[String]) References to secrets in the organisation's secret managers (`unrent_secret_source`), by name: `ref+<source>://<path>[#<key>]` (a path may hold `{env}`, the service's environment). Not secret: stored and shown as is; each server fetches the value at start and it never reaches Unrent's control plane. The source must exist and serve every environment the variable reaches (refer to the source's `name` so it is created first and removed last).
- `secrets_version` (String) Change it to send `secrets_wo` again.
- `secrets_wo` (Map[String], Sensitive, Write-only: never stored in the plan or state) Secret values by name (write-only, Terraform/OpenTofu ≥ 1.11): sealed to the environment's key, or to the key of every environment of the project that has one, once a server that holds each key has signed it. Sent when the names change or `secrets_version` changes.
- `variables` (Map[String]) Plain values by name.

### Read-Only

- `id` (String) `project/<project_id>` or `environment/<name>`
- `secret_names` (List[String]) Every secret of the layer (names only).

## Who owns each field

| Field | Owner |
|---|---|
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `override_file` | Terraform (sends the audited override of fields an `unrent.toml` sets) |
| `project_id` | Terraform |
| `references` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `scope` | Terraform |
| `secret_names` | Unrent (read-only: set by the platform, shown in the console) |
| `secrets_version` | Terraform |
| `secrets_wo` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `variables` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |

**`unrent.toml`.** When the service's repository has an `unrent.toml` that sets one of these fields, the file wins: a change is refused at plan time, naming the file; `override_file = true` changes it anyway (audited, and shown as drift until the file applies again).

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Each service the layer reaches gets a new config version, applied under its environment's approval floor.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_variables.example project/<project_id>   # or environment/<name>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_variables.example
  identity = {
    environment = "…" # optional
    project_id = "…" # optional
    scope = "…"
  }
}
```
