---
page_title: "unrent_secret_source Resource - unrent"
subcategory: ""
description: |-
  A secret manager services fetch secrets from at start (`ref+<name>://<path>[#<key>]` in `unrent_service_variables.references` or `unrent_variables.references`; the value never reaches Unrent's control plane).
---

# unrent_secret_source (Resource)

A secret manager services fetch secrets from at start (`ref+<name>://<path>[#<key>]` in `unrent_service_variables.references` or `unrent_variables.references`; the value never reaches Unrent's control plane). The credential is write-only: sealed on this machine to each server in the source's scope, never in the plan or the state, never returned. Every change is a policy job on each server: the provider prints the approval page and waits for approvers' passkeys (one per run with change sets). Needs an org admin. Destroying it is refused while a variable references it. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "vault_secret_id" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

# Vault with AppRole sign-in, for production only. The credential is sealed on this machine to each server that
# serves production; every change waits for approvers' passkeys (the provider prints the approval page).
resource "unrent_secret_source" "vault" {
  name            = "vault"
  secret_provider = "vault"
  address         = "https://vault.example.com:8200"
  auth_method     = "approle"
  environments    = ["production"]
  credential_wo = {
    role_id   = "6a1e0c7d-role"
    secret_id = var.vault_secret_id
  }
  credential_version = "1" # change it to send a new credential
}

# Services reference secrets by path; each server fetches the value at start ({env} is the service's environment).
resource "unrent_variables" "production_refs" {
  scope       = "environment"
  environment = "production"
  references = {
    DATABASE_PASSWORD = "ref+${unrent_secret_source.vault.name}://secret/{env}/db#password"
  }
}
```

## Schema

### Required

- `name` (String) The provider id, optionally `-<label>` (`vault`, `vault-eu`): what references name after `ref+`.
- `secret_provider` (String) `vault` (HashiCorp Vault or OpenBao), `infisical`, `doppler`, `awssm` (AWS Secrets Manager), `awsps` (AWS Parameter Store), `gcpsm` (Google Secret Manager), `azurekv` (Azure Key Vault), `onepassword` (1Password Connect) or `bitwarden`. A source keeps its provider (a change replaces it).

### Optional

- `address` (String) Self-hosted managers (vault, infisical, onepassword; bitwarden on your own server): `https://host[:port][/path]`.
- `allow_private` (Bool) The manager is on your own network (a private or loopback address; plain http allowed). Self-hosted managers only.
- `auth_method` (String) Vault: `token`, `approle` or `jwt` (server-key sign-in: each server signs its own tokens and no credential is stored).
- `ca_pem` (String) PEM CA certificates the servers trust for a self-hosted manager.
- `credential_version` (String) Change it to send `credential_wo` again. A server in scope that does not hold the source (enrolled since, or its job failed or expired) shows as a change here.
- `credential_wo` (Map[String], Sensitive, Write-only: never stored in the plan or state) The manager credential (write-only, Terraform/OpenTofu ≥ 1.11), by field: vault `token`, or `role_id` and `secret_id` (approle; none for jwt); infisical and azurekv `client_id` and `client_secret`; doppler and onepassword `token`; awssm and awsps `access_key_id`, `secret_access_key` and optionally `session_token`; gcpsm `service_account` (the key JSON); bitwarden `access_token`. Sent on create and when `credential_version`, `environments` or `auth_method` change.
- `environments` (Set[String]) The environments it serves (unset: every environment). The credential is sealed only to their servers, and the servers refuse references from other environments.
- `mount` (String) Vault approle or jwt: the auth mount path (default `approle` or `jwt`).
- `namespace` (String) Vault Enterprise or OpenBao namespace, like `team/a`.
- `project` (String) Infisical or Google Secret Manager: the project id.
- `region` (String) AWS: the region (`eu-central-1`); Bitwarden's cloud: `us` or `eu`.
- `role` (String) Vault jwt: the role the servers sign in with.
- `tenant` (String) Azure Key Vault: the directory (tenant) id or domain of the app registration.
- `vault_name` (String) Azure Key Vault: the vault name.

### Read-Only

- `host` (String) The API host the servers reach (added to their egress allow-list once approved).
- `id` (String) The name.
- `keyless` (Bool) Vault server-key sign-in: no credential is stored.
- `server_states` (Map[String]) By server id (`agt_…`): `set`, `pending_approval`, `configuring`, `failed`, `expired`, `not_set`, …
- `used_by` (List[String]) The services (`<environment>/<service>`) and layer variables that reference it.

## Who owns each field

| Field | Owner |
|---|---|
| `address` | Terraform |
| `allow_private` | Terraform when set; left as it is (the console's or the default) when not |
| `auth_method` | Terraform |
| `ca_pem` | Terraform |
| `credential_version` | Terraform |
| `credential_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `environments` | Terraform |
| `host` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `keyless` | Unrent (read-only: set by the platform, shown in the console) |
| `mount` | Terraform |
| `name` | Terraform |
| `namespace` | Terraform |
| `project` | Terraform |
| `region` | Terraform |
| `role` | Terraform |
| `secret_provider` | Terraform |
| `server_states` | Unrent (read-only: set by the platform, shown in the console) |
| `tenant` | Terraform |
| `used_by` | Unrent (read-only: set by the platform, shown in the console) |
| `vault_name` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Every change is a policy job on each server: the provider prints the approval page and waits for approvers' passkeys (one per run with change sets).
- `server_states`: By server id (`agt_…`): `set`, `pending_approval`, `configuring`, `failed`, `expired`, `not_set`, …

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_secret_source.example <name>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_secret_source.example
  identity = {
    name = "…"
  }
}
```
