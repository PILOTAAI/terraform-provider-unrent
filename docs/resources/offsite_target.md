---
page_title: "unrent_offsite_target Resource - unrent"
subcategory: ""
description: |-
  An SFTP or WebDAV destination of a server: backups of its databases and volumes are copied there as replicas (`backup_replicas` of `unrent_database`, `replicas` of `unrent_volume`) and verified every minute.
---

# unrent_offsite_target (Resource)

An SFTP or WebDAV destination of a server: backups of its databases and volumes are copied there as replicas (`backup_replicas` of `unrent_database`, `replicas` of `unrent_volume`) and verified every minute. Backups are encrypted to the organisation's backup recipient before they leave the server, so the server must hold it first (`unrent_backup_encryption`; depend on it). The password is write-only: sealed here to the server, never in the plan or the state. SFTP pins the host key; with `auth = "key"` the server makes a key and `public_key` shows its public half to add to the account's authorized_keys (the server keeps the same key across changes). Every change and the delete are policy jobs: the provider prints the approval page and waits for an approver's passkey. After a change the server tests the destination; `state` shows the result (a key login fails its test until the key is added). Needs an org admin. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "storage_box_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

# The server must hold the backup recipient first (unrent_backup_encryption): add it to depends_on.

# An SFTP destination with a key the server makes: add public_key to the account's authorized_keys.
resource "unrent_offsite_target" "box" {
  server_id = "agt_0123456789abcdefgh"
  target_id = "box"
  protocol  = "sftp"
  host      = "u123456.your-storagebox.de"
  port      = 23
  path      = "backups"
  user      = "u123456"
  host_key  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIICf9svRenC/PLKIL9nk6K/pxQgoiFC41wTNvoIncOxs"
}

# A WebDAV destination: the password is sealed on this machine to the server. Every change is a policy job (passkey).
resource "unrent_offsite_target" "dav" {
  server_id           = "agt_0123456789abcdefgh"
  target_id           = "dav"
  protocol            = "webdav"
  url                 = "https://u123456.your-storagebox.de/backups"
  user                = "u123456"
  password_wo         = var.storage_box_password
  credentials_version = "1"
}

output "box_public_key" {
  value = unrent_offsite_target.box.public_key
}
```

## Schema

### Required

- `protocol` (String)
- `server_id` (String)
- `target_id` (String) The destination's name on the server (what replicas refer to).
- `user` (String)

### Optional

- `auth` (String) SFTP: `key` (the server makes one; the default) or `password`.
- `credentials_version` (String) Change it to send a new `password_wo` (any other change sends it too).
- `host` (String) SFTP: the server name or address.
- `host_key` (String) SFTP: the host's public key line, e.g. from `ssh-keyscan -t ed25519 <host>` (pinned; the server reports its fingerprint as `host_key_fingerprint`).
- `password_wo` (String, Sensitive, Write-only: never stored in the plan or state) The password (write-only, Terraform/OpenTofu ≥ 1.11): WebDAV, or SFTP with `auth = "password"`. Sealed to the server, never stored; sent with every change.
- `path` (String) SFTP: the folder, e.g. `backups`.
- `port` (Number) SFTP: the port (22 when unset).
- `url` (String) WebDAV: the `https://` folder, without a trailing slash.

### Read-Only

- `host_key_fingerprint` (String)
- `id` (String)
- `public_key` (String) SFTP key login: the public key the server made. Add it to the account's authorized_keys.
- `state` (String) testing, ok, failed, untested, set_failed, …
- `used_by` (List[String]) What copies its backups here (`<env>/<database>` or `<env>/volume <name>`).

## Who owns each field

| Field | Owner |
|---|---|
| `auth` | Terraform |
| `credentials_version` | Terraform |
| `host` | Terraform |
| `host_key` | Terraform |
| `host_key_fingerprint` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `password_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `path` | Terraform |
| `port` | Terraform when set; left as it is (the console's or the default) when not |
| `protocol` | Terraform |
| `public_key` | Unrent (read-only: set by the platform, shown in the console) |
| `server_id` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `target_id` | Terraform |
| `url` | Terraform |
| `used_by` | Unrent (read-only: set by the platform, shown in the console) |
| `user` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Every change and the delete are policy jobs: the provider prints the approval page and waits for an approver's passkey.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_offsite_target.example <server_id>/<target_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_offsite_target.example
  identity = {
    server_id = "…"
    target_id = "…"
  }
}
```
