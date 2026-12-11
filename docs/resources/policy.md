---
page_title: "unrent_policy Resource - unrent"
subcategory: ""
description: |-
  The organisation's two-person rule (one per organisation): whoever requests a job cannot approve it.
---

# unrent_policy (Resource)

The organisation's two-person rule (one per organisation): whoever requests a job cannot approve it. The control plane applies a change at once; every server whose policy differs gets a `policy.approvals.set` job held for approver passkeys, which the provider waits for (`approval_timeout`) and never approves. With the rule on, the member whose token asked cannot approve them: another approver does. Destroying it leaves the rule as it is; set `two_person = false` and apply to turn it off. Needs an org admin.

## Example Usage

```terraform
# Whoever requests a job cannot approve it. Each server's policy job waits for another approver's passkey.
resource "unrent_policy" "this" {
  two_person = true
}
```

## Schema

### Required

- `two_person` (Bool) Whoever requests a job cannot approve it.

### Read-Only

- `id` (String)
- `servers_behind` (Set[String]) Servers (`agt_…`) that do not enforce the organisation's approval policy yet: their policy job waits for a passkey, failed, or their agent does not report a policy (update it).

## Who owns each field

| Field | Owner |
|---|---|
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `servers_behind` | Unrent (read-only: set by the platform, shown in the console) |
| `two_person` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- The control plane applies a change at once; every server whose policy differs gets a `policy.approvals.set` job held for approver passkeys, which the provider waits for (`approval_timeout`) and never approves.
- With the rule on, the member whose token asked cannot approve them: another approver does.
- `servers_behind`: Servers (`agt_…`) that do not enforce the organisation's approval policy yet: their policy job waits for a passkey, failed, or their agent does not report a policy (update it).

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_policy.example policy
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_policy.example
  identity = {
    id = "…"
  }
}
```
