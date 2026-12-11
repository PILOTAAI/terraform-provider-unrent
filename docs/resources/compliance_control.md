---
page_title: "unrent_compliance_control Resource - unrent"
subcategory: ""
description: |-
  One compliance control's settings (one per control of the catalogue): its owner, whether it is out of scope (with the reason) and its thresholds.
---

# unrent_compliance_control (Resource)

One compliance control's settings (one per control of the catalogue): its owner, whether it is out of scope (with the reason) and its thresholds. Its tests, evidence and tasks stay in the console. Needs an org admin, the `manage` scope (never a CI token) and the compliance add-on. Every change is audited; a new owner is evidence (GOV-03). Destroying it puts the defaults back: no owner, in scope, every threshold at its default.

## Example Usage

```terraform
# The platform lead owns risk exceptions, and an exception may last at most 30 days.
resource "unrent_compliance_control" "risk_exceptions" {
  control = "RSK-03"
  owner   = "usr_0123456789abcdefghij"
  thresholds = {
    max_days = 30
  }
}

# Out of scope, with the reason auditors read.
resource "unrent_compliance_control" "vendors" {
  control          = "VEN-01"
  excluded         = true
  exclusion_reason = "No third party processes customer data for this organisation"
}
```

## Schema

### Required

- `control` (String) The control, e.g. `CHG-04`.

### Optional

- `excluded` (Bool) Out of scope (needs `exclusion_reason`). Default false.
- `exclusion_reason` (String) Why it is out of scope, 10–300 characters (with `excluded = true`).
- `owner` (String) The member who owns it (a user id); unset: no owner.
- `thresholds` (Map[Number]) Threshold name → value within its bounds (the API refuses a name the control does not have, or a value out of bounds). Thresholds left out keep their default.

### Read-Only

- `id` (String)
- `title` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `control` | Terraform |
| `excluded` | Terraform when set; left as it is (the console's or the default) when not |
| `exclusion_reason` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `owner` | Terraform |
| `thresholds` | Terraform |
| `title` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_compliance_control.example <control>   # e.g. CHG-04
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_compliance_control.example
  identity = {
    control = "…"
  }
}
```
