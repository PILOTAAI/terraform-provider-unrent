---
page_title: "unrent_postgres_ha Resource - unrent"
subcategory: ""
description: |-
  A highly available Postgres cluster: three members managed by Patroni, one on each of three servers of an environment with the mesh on, with backups in the same tested off-site bucket on all three.
---

# unrent_postgres_ha (Resource)

A highly available Postgres cluster: three members managed by Patroni, one on each of three servers of an environment with the mesh on, with backups in the same tested off-site bucket on all three. **Creating it is a policy job**: an approver's passkey signs the exact servers each member's passwords and TLS key are sealed to; the provider waits for that approval, then for the three members to start. `synchronous` changes in place. Memory and encrypted disk capacity can increase member by member. Server placement, version and archive target are fixed. **Destroying it drops it**: one destructive job per member server, each waiting for approver passkeys; services are unlinked first and backups stay in the storage target. Available where highly available Postgres is turned on (otherwise the API answers 409 "coming next").

## Example Usage

```terraform
# Three Postgres members with Patroni, one per server, backed up to the same tested bucket on all three.
# The grant waits for an approver's passkey (the approval page is in the apply's log).
resource "unrent_postgres_ha" "orders" {
  environment = "production"
  name        = "orders"
  server_ids  = ["agt_0123456789abcdefgh", "agt_1123456789abcdefgh", "agt_2123456789abcdefgh"]
  version     = "18"
  memory_mb   = 2048
  storage_id  = "offsite"
  synchronous = true
}
```

## Schema

### Required

- `environment` (String)
- `name` (String) Lower-case letters and digits: a DNS name of each member, and the host services connect to.
- `server_ids` (List[String]) The three member servers, in member order (m1, m2, m3).
- `storage_id` (String) An `unrent_storage_target` id set and tested on all three servers, pointing at the same bucket (not `local`).

### Optional

- `disk_gb` (Number) Encrypted local disk capacity per member in GiB. Set at creation to enable encrypted storage. Increasing it requires a verified leader backup and one passkey approval per member.
- `memory_mb` (Number) Memory limit of each member (default 1024 MiB). Increases are applied in place with a separate passkey approval per member. Shrinking is refused.
- `synchronous` (Bool) Synchronous replication: a commit waits for a standby (changes in place, a job on a member).
- `version` (String) Postgres `17` or `18` (default: 18).

### Read-Only

- `encrypted` (Bool) Backups are encrypted with the organisation's recovery kit.
- `host` (String) The host services on a member server connect to (the cluster's router there).
- `id` (String) `<environment>/<name>`.
- `port` (Number)
- `router_repair_job_id` (String) The active router repair job, if present. Request each repair through the maintenance workflow.
- `router_repair_job_state` (String) The active router repair job state, if present. A job in pending_approval waits for a passkey.
- `router_repair_stage` (String) The most recent router repair stage, if requested.
- `state` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `disk_gb` | Terraform when set; left as it is (the console's or the default) when not |
| `encrypted` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `host` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `memory_mb` | Terraform when set; left as it is (the console's or the default) when not |
| `name` | Terraform |
| `port` | Unrent (read-only: set by the platform, shown in the console) |
| `router_repair_job_id` | Unrent (read-only: set by the platform, shown in the console) |
| `router_repair_job_state` | Unrent (read-only: set by the platform, shown in the console) |
| `router_repair_stage` | Unrent (read-only: set by the platform, shown in the console) |
| `server_ids` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `storage_id` | Terraform |
| `synchronous` | Terraform when set; left as it is (the console's or the default) when not |
| `version` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- **Creating it is a policy job**: an approver's passkey signs the exact servers each member's passwords and TLS key are sealed to; the provider waits for that approval, then for the three members to start.
- **Destroying it drops it**: one destructive job per member server, each waiting for approver passkeys; services are unlinked first and backups stay in the storage target.
- `disk_gb`: Increasing it requires a verified leader backup and one passkey approval per member.
- `memory_mb`: Increases are applied in place with a separate passkey approval per member.
- `router_repair_job_state`: A job in pending_approval waits for a passkey.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_postgres_ha.example <environment>/<name>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_postgres_ha.example
  identity = {
    environment = "…"
    name = "…"
  }
}
```
