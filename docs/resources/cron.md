---
page_title: "unrent_cron Resource - unrent"
subcategory: ""
description: |-
  A schedule: `command` runs in a new container of the service's image, on its server, at `schedule` (in `timezone`, UTC by default).
---

# unrent_cron (Resource)

A schedule: `command` runs in a new container of the service's image, on its server, at `schedule` (in `timezone`, UTC by default). The provider waits for the server to confirm each change.

## Example Usage

```terraform
resource "unrent_cron" "cleanup" {
  environment = "production"
  service     = unrent_service.web.name
  name        = "cleanup"
  schedule    = "0 3 * * *" # 5 fields, UTC
  command     = ["node", "scripts/cleanup.js"]
  timeout_s   = 600
}
```

## Schema

### Required

- `command` (List[String]) The argv (no shell): e.g. `["node", "cleanup.js"]`.
- `environment` (String)
- `name` (String)
- `schedule` (String) A 5-field cron expression, e.g. `0 3 * * *`, in `timezone` (UTC by default).
- `service` (String)

### Optional

- `timeout_s` (Number)
- `timezone` (String) The IANA time zone `schedule` is read in (default `UTC`). Daylight saving: a local time that does not exist does not run (recorded as skipped), one that exists twice runs once; an hour field of `*` follows real time.

### Read-Only

- `id` (String)
- `state` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `command` | Terraform |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `name` | Terraform |
| `schedule` | Terraform |
| `service` | Terraform |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `timeout_s` | Terraform when set; left as it is (the console's or the default) when not |
| `timezone` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_cron.example <environment>/<service>/<name>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_cron.example
  identity = {
    environment = "…"
    name = "…"
    service = "…"
  }
}
```
