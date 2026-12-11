---
page_title: "unrent_compliance_exception Resource - unrent"
subcategory: ""
description: |-
  An exception for a failing compliance control (or one of its tests, one subject, one environment) until a time at most 90 days ahead, with the reason and the compensating control.
---

# unrent_compliance_exception (Resource)

An exception for a failing compliance control (or one of its tests, one subject, one environment) until a time at most 90 days ahead, with the reason and the compensating control. Terraform only **requests** it: it covers nothing until an approver approves it with a passkey on `approve_url` in the console (a token never can; under the two-person rule, not the requester). The provider waits for the approval up to `approval_timeout`; when it is not approved in time, the apply warns with the page, the exception stays `requested`, and the next apply waits again. Every field is the approved request, so changing one replaces the exception (a new request, approved again). A revoked or expired exception is planned anew. Destroying it revokes it. Needs an org admin, the `manage` scope (never a CI token) and the compliance add-on.

## Example Usage

```terraform
# Requested by Terraform; it covers the failing test only once an approver approves it with a passkey in the console.
resource "unrent_compliance_exception" "legacy_redis" {
  control      = "CHG-04"
  test         = "t.chg.no_unmanaged"
  reason       = "Legacy Redis runs outside Unrent until the migration in January"
  compensating = "Bound to the private network only; its configuration is reviewed weekly"
  expires_at   = "2027-01-31T00:00:00Z"
}
```

## Schema

### Required

- `compensating` (String) The compensating control, 10–500 characters.
- `control` (String) The control, e.g. `CHG-04`.
- `expires_at` (String) When it ends: an RFC 3339 time at most 90 days after it is requested, e.g. `2027-01-31T00:00:00Z`.
- `reason` (String) Why, 10–500 characters.

### Optional

- `environment` (String) An environment; unset: every environment.
- `subject` (String) The failing subject as the result names it (a server, a service, a database); unset: every subject.
- `test` (String) One of the control's tests (unset: all of them).

### Read-Only

- `approve_url` (String) The console page where an approver approves it.
- `approved_by` (String)
- `id` (String)
- `requested_by` (String)
- `state` (String) `requested` (waiting for an approver's passkey) or `active`.

## Who owns each field

| Field | Owner |
|---|---|
| `approve_url` | Unrent (read-only: set by the platform, shown in the console) |
| `approved_by` | Unrent (read-only: set by the platform, shown in the console) |
| `compensating` | Terraform |
| `control` | Terraform |
| `environment` | Terraform |
| `expires_at` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `reason` | Terraform |
| `requested_by` | Unrent (read-only: set by the platform, shown in the console) |
| `state` | Unrent (read-only: set by the platform, shown in the console) |
| `subject` | Terraform |
| `test` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Terraform only **requests** it: it covers nothing until an approver approves it with a passkey on `approve_url` in the console (a token never can; under the two-person rule, not the requester).
- The provider waits for the approval up to `approval_timeout`; when it is not approved in time, the apply warns with the page, the exception stays `requested`, and the next apply waits again.
- `approve_url`: The console page where an approver approves it.
- `state`: `requested` (waiting for an approver's passkey) or `active`.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_compliance_exception.example cex_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_compliance_exception.example
  identity = {
    id = "…"
  }
}
```
