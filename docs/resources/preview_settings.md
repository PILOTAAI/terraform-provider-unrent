---
page_title: "unrent_preview_settings Resource - unrent"
subcategory: ""
description: |-
  Previews of one service built from a repository (GitHub, GitHub Enterprise Server, Bitbucket, GitLab or Gitea): each pull request against its branch gets a preview environment `pr-<number>` with a default hostname, built from the head commit, torn down when the pull request closes.
---

# unrent_preview_settings (Resource)

Previews of one service built from a repository (GitHub, GitHub Enterprise Server, Bitbucket, GitLab or Gitea): each pull request against its branch gets a preview environment `pr-<number>` with a default hostname, built from the head commit, torn down when the pull request closes. A preview copies the configuration of `config_from` without secrets, except the ones named in `allow_secrets`. Previews are refused for a preview environment and for a cardholder-data environment (PCI DSS). How many may be open and their memory are the organisation's, in `unrent_preview_limits`. Destroying this resource turns previews of the service off. Needs an admin of the service's project and the `manage` scope.

## Example Usage

```terraform
# Each pull request against the api's branch gets a preview pr-<number>, configured like staging, which may receive
# only the Stripe test key of all its secrets.
resource "unrent_preview_settings" "api" {
  environment   = unrent_service.api.environment
  service       = unrent_service.api.name
  config_from   = "staging"
  allow_secrets = ["STRIPE_TEST_KEY"]
}
```

## Schema

### Required

- `environment` (String)
- `service` (String) A service built from a repository.

### Optional

- `allow_secrets` (Set[String]) Names of the secrets a preview may receive (at most 50). Every other secret is left out: a preview runs code from a pull request.
- `config_from` (String) The environment whose configuration (variables and plain values) a preview copies. Default: the service's own environment.
- `enabled` (Bool) Pull requests get previews. Default true.
- `server_id` (String) The server previews run on. Default: the service's server.

### Read-Only

- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `allow_secrets` | Terraform when set; left as it is (the console's or the default) when not |
| `config_from` | Terraform when set; left as it is (the console's or the default) when not |
| `enabled` | Terraform when set; left as it is (the console's or the default) when not |
| `environment` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `server_id` | Terraform |
| `service` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_preview_settings.example <environment>/<service>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_preview_settings.example
  identity = {
    environment = "…"
    service = "…"
  }
}
```
