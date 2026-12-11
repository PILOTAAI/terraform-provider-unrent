---
page_title: "unrent_volume Resource - unrent"
subcategory: ""
description: |-
  An app volume (`unrent-<environment>-vol-<name>`) on one server, snapshotted every `interval_hours` to local disk or a storage target of that server, with SQLite files streamed by Litestream.
---

# unrent_volume (Resource)

An app volume (`unrent-<environment>-vol-<name>`) on one server, snapshotted every `interval_hours` to local disk or a storage target of that server, with SQLite files streamed by Litestream. `replicas` (other targets its snapshots are copied to) change in place as a policy job that waits for an approver's passkey. The server, storage target, interval and SQLite files are not changed through the API, so the plan refuses them. **Destroying it deletes it**: a destructive job waits for an approver's passkey, takes and verifies a final snapshot, then deletes the unmounted live volume and its restore copies. Existing backup snapshots remain. Services mount volumes in the console (Services → Volumes) until the service resource takes them.

## Example Usage

```terraform
# Snapshots every 6 hours to an S3 target of the server, the SQLite file streamed with Litestream, and the snapshots
# copied to the server's disk too (a policy change: it waits for an approver's passkey).
resource "unrent_volume" "uploads" {
  environment    = "production"
  name           = "uploads"
  server_id      = "agt_0123456789abcdefgh"
  storage_id     = "offsite"
  interval_hours = 6
  sqlite         = ["app.db"]
  replicas       = ["local"]
}
```

## Schema

### Required

- `environment` (String)
- `name` (String) Lower-case letters, digits and single dashes.
- `server_id` (String)

### Optional

- `interval_hours` (Number) Hours between snapshots (1–168, default 24).
- `replicas` (List[String]) Up to three other storage targets of the server its snapshots are copied to (`local`, S3, SFTP or WebDAV; not `storage_id`). Unset: not managed here. A change is a policy job that waits for an approver's passkey; `[]` stops copying.
- `sqlite` (List[String]) Up to four SQLite files, relative to the volume (e.g. `app.db`), streamed with Litestream.
- `storage_id` (String) Where snapshots go: `local` (default) or an S3 `unrent_storage_target` of the same server (SFTP and WebDAV destinations are replicas only).

### Read-Only

- `docker_volume` (String) The Docker volume on the server.
- `id` (String) `<environment>/<name>`.
- `state` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `docker_volume` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `interval_hours` | Terraform when set; left as it is (the console's or the default) when not |
| `name` | Terraform |
| `replicas` | Terraform |
| `server_id` | Terraform |
| `sqlite` | Terraform when set; left as it is (the console's or the default) when not |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `storage_id` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- `replicas` (other targets its snapshots are copied to) change in place as a policy job that waits for an approver's passkey.
- **Destroying it deletes it**: a destructive job waits for an approver's passkey, takes and verifies a final snapshot, then deletes the unmounted live volume and its restore copies.
- `replicas`: A change is a policy job that waits for an approver's passkey; `[]` stops copying.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_volume.example <environment>/<name>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_volume.example
  identity = {
    environment = "…"
    name = "…"
  }
}
```
