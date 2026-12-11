---
page_title: "unrent_storage_target Resource - unrent"
subcategory: ""
description: |-
  An S3-compatible bucket (AWS, Cloudflare R2, Backblaze B2 or any S3 endpoint) a server backs databases up to.
---

# unrent_storage_target (Resource)

An S3-compatible bucket (AWS, Cloudflare R2, Backblaze B2 or any S3 endpoint) a server backs databases up to. The keys are write-only: sealed to that server before they are sent, never in the plan or the state. Every change is a policy job: the provider prints the approval page and waits for an approver's passkey. The server must encrypt backups first (Settings → Backup encryption). Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "r2_key_id" {
  type      = string
  ephemeral = true
}
variable "r2_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

# A policy job: the apply waits until an approver approves it with a passkey in the console.
resource "unrent_storage_target" "r2" {
  server_id            = "agt_0123456789abcdefgh"
  target_id            = "r2"
  storage_provider     = "r2"
  bucket               = "acme-backups"
  endpoint             = "https://<account>.r2.cloudflarestorage.com"
  access_key_id_wo     = var.r2_key_id
  secret_access_key_wo = var.r2_secret
  credentials_version  = "1"
}
```

## Schema

### Required

- `access_key_id_wo` (String, Sensitive, Write-only: never stored in the plan or state) Write-only (Terraform/OpenTofu ≥ 1.11); sealed to the server.
- `bucket` (String)
- `secret_access_key_wo` (String, Sensitive, Write-only: never stored in the plan or state) Write-only (Terraform/OpenTofu ≥ 1.11); sealed to the server.
- `server_id` (String)
- `storage_provider` (String)
- `target_id` (String) The target's name on the server (what `unrent_database.storage_id` refers to).

### Optional

- `credentials_version` (String) Change it to send new keys (any other change sends them too).
- `endpoint` (String) https:// endpoint; required for r2, b2 and s3.
- `force_path_style` (Bool)
- `prefix` (String)
- `region` (String) e.g. `us-east-1`; `auto` for R2 (the default there).
- `storage_class` (String)
- `versioning` (String)

### Read-Only

- `id` (String)
- `state` (String) pending_approval, configuring, testing, ok, …

## Who owns each field

| Field | Owner |
|---|---|
| `access_key_id_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `bucket` | Terraform |
| `credentials_version` | Terraform |
| `endpoint` | Terraform |
| `force_path_style` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `prefix` | Terraform |
| `region` | Terraform |
| `secret_access_key_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `server_id` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `storage_class` | Terraform |
| `storage_provider` | Terraform |
| `target_id` | Terraform |
| `versioning` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Every change is a policy job: the provider prints the approval page and waits for an approver's passkey.
- `state`: pending_approval, configuring, testing, ok, …

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_storage_target.example <server_id>/<target_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_storage_target.example
  identity = {
    server_id = "…"
    target_id = "…"
  }
}
```
