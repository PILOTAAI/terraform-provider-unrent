---
page_title: "unrent_service_rules Resource - unrent"
subcategory: ""
description: |-
  Which services of one environment may talk to each other, on which ports (Environment → Who can talk to whom; docs/service-rules.md).
---

# unrent_service_rules (Resource)

Which services of one environment may talk to each other, on which ports (Environment → Who can talk to whom; docs/service-rules.md). Without this resource every container of the environment reaches every other. `observe` blocks nothing and lists in the console what `enforce` would block; `enforce` lets only the rules and the built-in paths (replies, the ingress to routed services, public ports, linked databases, a database's own containers, the mesh) through. A change that only narrows (a rule or port removed, observe to enforce) is applied at once, each server checking it is narrower; one that opens a path (a rule or port added, enforce to observe) is a policy job: the provider prints the approval page and waits for approvers' passkeys, and never approves. Destroying it turns the rules off, which needs the passkeys too. Rules may name services or databases that do not run yet: they are inert until they do (`unresolved`). Needs an admin of the environment.

## Example Usage

```terraform
# Only api may reach the database on 5432; worker may reach api on 8080 and its admin range; nothing else between
# the environment's containers (the ingress, public ports, linked databases and the mesh keep working: built in).
# Start with mode = "observe" to see in the console what enforce would block, then switch to "enforce": both narrow
# what passes, so they apply without approval. Adding a rule or a port later opens a path: the apply prints the
# approval page and waits for approvers' passkeys.
resource "unrent_service_rules" "production" {
  environment = "production"
  mode        = "enforce"

  rule {
    from     = "api"
    to       = "postgres_main"
    to_type  = "database"
    protocol = "tcp"
    ports    = ["5432"]
  }

  rule {
    from     = "worker"
    to       = "api"
    protocol = "tcp"
    ports    = ["8080", "9000-9010"]
  }
}
```

## Schema

### Required

- `environment` (String) The environment.
- `mode` (String) `observe` (nothing blocked; what would be is shown) or `enforce`. No resource is `off`.

### Optional

- `intra_service` (Bool) Replicas of one service reach each other on every port (default true).
- `override_file` (Bool) Change fields an `unrent.toml` sets anyway (the API's `override_file`: audited, and shown as drift until the file applies again). Without it, a change to such a field is refused at plan time (or at apply where it cannot be checked earlier), naming the file.

### Read-Only

- `approve_url` (String) Where approvers sign the waiting change.
- `generation` (Number) The policy's generation (the next change starts from it).
- `id` (String) The environment.
- `pending_job_id` (String) A change waiting for approval or running, if any.
- `status` (String) Each server's state, e.g. `enforced on 2 of 2 servers`.
- `unresolved` (List[String]) Names the rules use that no container holds on any server (`service:billing`): inert until they run.

### Block `rule`

One allowed path: the containers of `from` may open `protocol` connections to `to` on `ports`. At most 256, one per (from, to, to_type, protocol).

### rule Required

- `from` (String) The service that connects.
- `ports` (Set[String]) Ports (`"5432"`) or ranges (`"9000-9010"`), at most 16, neither overlapping nor touching.
- `protocol` (String) `tcp` or `udp`.
- `to` (String) The service or database it connects to.

### rule Optional

- `to_type` (String) `service` (default) or `database`.

## Who owns each field

| Field | Owner |
|---|---|
| `approve_url` | Unrent (read-only: set by the platform, shown in the console) |
| `environment` | Terraform |
| `generation` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `intra_service` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `mode` | Terraform, unless the service's `unrent.toml` sets it (then the file, see below) |
| `override_file` | Terraform (sends the audited override of fields an `unrent.toml` sets) |
| `pending_job_id` | Unrent (read-only: set by the platform, shown in the console) |
| `status` | Unrent (read-only: set by the platform, shown in the console) |
| `unresolved` | Unrent (read-only: set by the platform, shown in the console) |
| `rule` (block) | Terraform |

**`unrent.toml`.** When the service's repository has an `unrent.toml` that sets one of these fields, the file wins: a change is refused at plan time, naming the file; `override_file = true` changes it anyway (audited, and shown as drift until the file applies again).

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- A change that only narrows (a rule or port removed, observe to enforce) is applied at once, each server checking it is narrower; one that opens a path (a rule or port added, enforce to observe) is a policy job: the provider prints the approval page and waits for approvers' passkeys, and never approves.
- Destroying it turns the rules off, which needs the passkeys too.
- `approve_url`: Where approvers sign the waiting change.
- `pending_job_id`: A change waiting for approval or running, if any.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_service_rules.example <environment>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_service_rules.example
  identity = {
    environment = "…"
  }
}
```
