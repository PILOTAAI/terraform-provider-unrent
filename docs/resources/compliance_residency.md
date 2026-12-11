---
page_title: "unrent_compliance_residency Resource - unrent"
subcategory: ""
description: |-
  The organisation's data residency policy (one per organisation): the zones personal data may be stored and processed in, and exact hosts allowed in a zone they cannot be proven to be in.
---

# unrent_compliance_residency (Resource)

The organisation's data residency policy (one per organisation): the zones personal data may be stored and processed in, and exact hosts allowed in a zone they cannot be proven to be in. The servers enforce it themselves and refuse any other destination. Setting or changing it is a policy job on every server, held for approver passkeys: the provider prints the approval page and waits (one passkey approves every held job of the run), then follows each job until the server applied it. Destroying it removes the policy, through the same approved jobs. Needs an org admin and the `manage` scope (never a CI token); free on every plan.

## Example Usage

```terraform
# Personal data stays in the EU; our own vault in Frankfurt is allowed although its zone cannot be proven. Each server
# applies the policy only once approvers sign it with their passkeys.
resource "unrent_compliance_residency" "this" {
  zones = ["eu"]
  exceptions = [{
    host = "vault.internal.example.com"
    zone = "eu"
    note = "Our own rack in Frankfurt"
  }]
}
```

## Schema

### Required

- `zones` (Set[String]) The allowed zones (at least one): `eu`, `uk`, `ch`, `us`, `ca`, `mx`, `br`, `jp`, `kr`, `au`, `nz`, `sg`, `in`, `id`, `my`, `th`, `hk`, `tw`, `il`, `ae`, `bh`, `za`.

### Optional

- `exceptions` (Attributes) Hosts (up to 32) allowed in a zone they cannot be proven to be in; the zone must be one of `zones`. An exception never overrides a provable zone.
  - `exceptions.host` 
  - `exceptions.note` Why (up to 300 characters); not enforced.
  - `exceptions.zone` 

### Read-Only

- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `exceptions` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `zones` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Setting or changing it is a policy job on every server, held for approver passkeys: the provider prints the approval page and waits (one passkey approves every held job of the run), then follows each job until the server applied it.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_compliance_residency.example compliance-residency
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_compliance_residency.example
  identity = {
    id = "…"
  }
}
```
