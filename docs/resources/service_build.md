---
page_title: "unrent_service_build Resource - unrent"
subcategory: ""
description: |-
  The build secrets of a repository service that this configuration owns (BuildKit `--secret`, read in the Dockerfile with `RUN --mount=type=secret,id=<NAME>`; never in the image).
---

# unrent_service_build (Resource)

The build secrets of a repository service that this configuration owns (BuildKit `--secret`, read in the Dockerfile with `RUN --mount=type=secret,id=<NAME>`; never in the image). Build secrets are write-only: sealed on this machine to every server of the organisation before they are sent, never in the plan or the state; bump `build_secrets_version` to send new values. Build secrets set elsewhere are left alone. Nothing here waits for an approval: a secret travels with the service's next build. The service's watch paths are `unrent_service`'s `watch_paths`. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "npm_token" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

resource "unrent_service_build" "web" {
  environment = "production"
  service     = "web" # a repository service
  # The watch paths are unrent_service's watch_paths; this resource owns the build secrets only.
  # Read in the Dockerfile with RUN --mount=type=secret,id=NPM_TOKEN; never in the image.
  # Sealed to every server before it leaves this machine; bump build_secrets_version to send new values.
  build_secrets_wo      = { NPM_TOKEN = var.npm_token }
  build_secrets_version = "2026-11-21"
}
```

## Schema

### Required

- `environment` (String)
- `service` (String) A repository service (an image service has no build).

### Optional

- `build_secrets_version` (String) Change it (e.g. a date or a counter) to send `build_secrets_wo` again. A managed secret deleted elsewhere, or not sealed to a server added since, shows as a change here.
- `build_secrets_wo` (Map[String], Sensitive, Write-only: never stored in the plan or state) Build secret values by name (write-only, Terraform/OpenTofu ≥ 1.11). Sent when the names change or `build_secrets_version` changes.

### Read-Only

- `build_secret_names` (List[String]) Every build secret the service has (names only).
- `builds_on` (String) The server the next build runs on (a builder server or the service's own); null when the next build cannot run.
- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `build_secret_names` | Unrent (read-only: set by the platform, shown in the console) |
| `build_secrets_version` | Terraform |
| `build_secrets_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `builds_on` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `service` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Nothing here waits for an approval: a secret travels with the service's next build.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_service_build.example <environment>/<service>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_service_build.example
  identity = {
    environment = "…"
    service = "…"
  }
}
```
