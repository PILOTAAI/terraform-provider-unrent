---
page_title: "unrent_compliance_settings Resource - unrent"
subcategory: ""
description: |-
  The compliance program (one per organisation): the frameworks in scope.
---

# unrent_compliance_settings (Resource)

The compliance program (one per organisation): the frameworks in scope. Creating it starts the program when it is not started yet; from then on failing controls open tasks and `control_failing` alerts, phase by phase (foundations at once, policies and records after 14 days, exercises after 45). The program cannot be stopped: destroying this resource only removes it from the state, and the frameworks stay. Evidence, audits, access reviews and exports stay in the console. Needs an org admin and the `manage` scope (never a CI token); free on every plan.

## Example Usage

```terraform
# Start the compliance program for SOC 2 and ISO 27001 (or, once started, keep exactly these frameworks in scope).
resource "unrent_compliance_settings" "this" {
  frameworks = ["tsc-2017", "iso27001-2022"]
}
```

## Schema

### Required

- `frameworks` (Set[String]) The frameworks in scope (at least one): `tsc-2017` (SOC 2), `iso27001-2022`, `pci-dss-4.0.1`, `nist-csf-2.0`, `nist-800-53r5`, `ssdf-1.1`.

### Read-Only

- `id` (String)
- `started_at` (Number) When the program started (ms since the epoch).
- `started_by` (String) Who started it.

## Who owns each field

| Field | Owner |
|---|---|
| `frameworks` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `started_at` | Unrent (read-only: set by the platform, shown in the console) |
| `started_by` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_compliance_settings.example compliance-settings
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_compliance_settings.example
  identity = {
    id = "…"
  }
}
```
