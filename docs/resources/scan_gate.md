---
page_title: "unrent_scan_gate Resource - unrent"
subcategory: ""
description: |-
  An environment's image scan gate and its allow-list (one per environment).
---

# unrent_scan_gate (Resource)

An environment's image scan gate and its allow-list (one per environment). With the gate on, each deploy waits for a scan of its image on the server and is blocked when more fixable Critical (or High) findings remain than the thresholds allow, after removing the findings on the allow-list; a failed or stale scan blocks too. Overriding a blocked deploy stays an approver's passkey in the console. This resource owns the whole allow-list: an exception added in the console shows as drift and is removed on apply. Every exception expires, at most 90 days ahead; an expired one no longer counts and stays listed until it is changed or removed. Destroying the resource turns the gate off, puts the thresholds back to 0 and removes every exception. Needs an admin of the environment's project and the `manage` scope (never a CI token).

## Example Usage

```terraform
# Production deploys wait for a scan of their image and are blocked by any fixable Critical finding or more than two
# fixable High ones, except one accepted until the end of January.
resource "unrent_scan_gate" "production" {
  environment  = "production"
  max_critical = 0
  max_high     = 2
  allow = [{
    vuln       = "CVE-2024-45337"
    reason     = "The SSH server package is not used by the app"
    expires_at = "2027-01-31T00:00:00Z"
  }]
}
```

## Schema

### Required

- `environment` (String)

### Optional

- `allow` (Attributes) Exceptions (at most 200): findings the gate does not count, by id or a CVE alias, until they expire.
  - `allow.expires_at` When the exception stops counting: an RFC 3339 time at most 90 days after it is applied, e.g. `2027-01-31T00:00:00Z`.
  - `allow.reason` Why it is accepted (3–200 characters), shown in the console and the audit log.
  - `allow.vuln` The vulnerability id: `CVE-2024-12345`, `GHSA-xxxx-xxxx-xxxx` or another database's id.
- `enabled` (Bool) Deploys wait for a scan and are blocked above the thresholds. Default true.
- `max_critical` (Number) Fixable Critical findings a deploy may have (0: none). Default 0.
- `max_high` (Number) Fixable High findings a deploy may have. Default 0.
- `report_only` (Bool) Evaluate and audit scan results after deployment. Requires enabled = false. Default false.

### Read-Only

- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `allow` | Terraform when set; left as it is (the console's or the default) when not |
| `enabled` | Terraform when set; left as it is (the console's or the default) when not |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `max_critical` | Terraform when set; left as it is (the console's or the default) when not |
| `max_high` | Terraform when set; left as it is (the console's or the default) when not |
| `report_only` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Overriding a blocked deploy stays an approver's passkey in the console.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_scan_gate.example <environment>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_scan_gate.example
  identity = {
    environment = "…"
  }
}
```
