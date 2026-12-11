---
page_title: "unrent_registry_host Resource - unrent"
subcategory: ""
description: |-
  A private container registry host the organisation's services may pull from (docker.io, ghcr.io, public.ecr.aws, quay.io and registry.gitlab.com are always allowed).
---

# unrent_registry_host (Resource)

A private container registry host the organisation's services may pull from (docker.io, ghcr.io, public.ecr.aws, quay.io and registry.gitlab.com are always allowed). Needs the organisation's owner. Removing it needs its credentials gone first.

## Example Usage

```terraform
# Allow a private registry (the organisation's owner).
resource "unrent_registry_host" "acme" {
  host = "registry.example.com"
}
```

## Schema

### Required

- `host` (String) e.g. `registry.example.com` or `registry.example.com:5000` (lower case, no scheme).

### Read-Only

- `id` (String) The host.

## Who owns each field

| Field | Owner |
|---|---|
| `host` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_registry_host.example <host>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_registry_host.example
  identity = {
    host = "…"
  }
}
```
