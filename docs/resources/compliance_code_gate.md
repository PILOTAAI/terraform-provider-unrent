---
page_title: "unrent_compliance_code_gate Resource - unrent"
subcategory: ""
description: |-
  An environment's code-scanning policy, the code deploy gate (one per environment): per category off, report or block, and whether builds run Opengrep with Unrent's rules.
---

# unrent_compliance_code_gate (Resource)

An environment's code-scanning policy, the code deploy gate (one per environment): per category off, report or block, and whether builds run Opengrep with Unrent's rules. Overriding a held deploy stays an approver's passkey in the console, and accepting a finding is the console's triage. Fields left out keep the environment's value. Destroying it puts the default back: off, or for production-tier environments once compliance scope is set, secrets block and the rest report. Needs an admin of the environment's project and the `manage` scope (never a CI token); free on every plan.

## Example Usage

```terraform
# A secret in the code or a High or Critical vulnerable dependency never deploys to production; static analysis is
# recorded.
resource "unrent_compliance_code_gate" "production" {
  environment             = "production"
  secret_scanning         = "block"
  dependency_scanning     = "block"
  dependency_min_severity = "high"
  static_analysis         = "report"
}
```

## Schema

### Required

- `environment` (String)

### Optional

- `dependency_min_severity` (String) Dependency findings at or above this severity block (with `dependency_scanning = "block"`): `critical`, `high`, `medium` or `low`.
- `dependency_scanning` (String) Vulnerable dependencies: `off`, `report` (scan and record) or `block` (a build with an open finding of this category does not deploy). Left out: the environment's value.
- `opengrep` (Bool) Run Opengrep with Unrent's rules in the build (needs the agent's Opengrep image).
- `secret_scanning` (String) Secrets in the code: `off`, `report` (scan and record) or `block` (a build with an open finding of this category does not deploy). Left out: the environment's value.
- `static_analysis` (String) Static analysis (SARIF uploads, GitHub code scanning, Opengrep): `off`, `report` (scan and record) or `block` (a build with an open finding of this category does not deploy). Left out: the environment's value.

### Read-Only

- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `dependency_min_severity` | Terraform when set; left as it is (the console's or the default) when not |
| `dependency_scanning` | Terraform when set; left as it is (the console's or the default) when not |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `opengrep` | Terraform when set; left as it is (the console's or the default) when not |
| `secret_scanning` | Terraform when set; left as it is (the console's or the default) when not |
| `static_analysis` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Overriding a held deploy stays an approver's passkey in the console, and accepting a finding is the console's triage.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_compliance_code_gate.example <environment>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_compliance_code_gate.example
  identity = {
    environment = "…"
  }
}
```
