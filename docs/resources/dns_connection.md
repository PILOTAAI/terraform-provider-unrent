---
page_title: "unrent_dns_connection Resource - unrent"
subcategory: ""
description: |-
  A DNS provider connection: one zone, through a provider of Unrent's registry, so Unrent creates a domain's records (`unrent_domain.dns_connection_id`) and obtains wildcard certificates by DNS-01 there.
---

# unrent_dns_connection (Resource)

A DNS provider connection: one zone, through a provider of Unrent's registry, so Unrent creates a domain's records (`unrent_domain.dns_connection_id`) and obtains wildcard certificates by DNS-01 there. The credential is verified against the provider's API to reach exactly that zone (Unrent then refuses any change outside it), sealed by the control plane and never returned: `credential_wo` is write-only (Terraform/OpenTofu ≥ 1.11), never in the plan or the state. A connection cannot be changed in place: a new credential (`credential_version`), provider or zone replaces it. Keyless providers (`gcloud`, `azure`) store no secret: the first apply prints the one-time setup to run in your cloud and the connection id; set `federated_connection_id` to it and apply again. Needs an org admin.

## Example Usage

```terraform
variable "digitalocean_dns_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Unrent creates domains' records in example.com through this connection (unrent_domain.dns_connection_id) and gets
# wildcard certificates by DNS-01 there. The token is write-only: verified, sealed by Unrent, never in the state.
resource "unrent_dns_connection" "example_com" {
  dns_provider       = "digitalocean"
  zone_id            = "example.com"
  credential_wo      = { token = var.digitalocean_dns_token }
  credential_version = "1" # change it to connect again with a new token
  # A DigitalOcean token reaches every domain of its account: stored only once you accept that.
  acknowledge_project_scope = true
}

# Keyless (nothing secret stored): the first apply prints the one-time setup to run in Google Cloud and the
# connection id; set federated_connection_id to it and apply again.
resource "unrent_dns_connection" "gcloud" {
  dns_provider            = "gcloud"
  zone_id                 = "example-org" # the managed zone's name
  credential_wo           = { project_id = "acme-dns-1", project_number = "123456789012" }
  federated_connection_id = "dnc_0123456789abcdef0123"
}
```

## Schema

### Required

- `dns_provider` (String) The registry id: `cloudflare`, `route53`, `gcloud`, `azure`, `digitalocean`, `hetzner`, `vultr`, `linode`, `scaleway`, `ovh`, `porkbun`, `gandi`, `dnsimple` or `desec`.
- `zone_id` (String) The zone as the provider names it: Cloudflare's zone ID, Route 53's hosted zone ID, Cloud DNS's managed zone name; the domain name for most others.

### Optional

- `acknowledge_project_scope` (Bool) The credential reaches more than this zone (a whole project or account, e.g. DigitalOcean or Hetzner tokens): store it anyway. Without it such a credential is refused with what else it reaches. Read that first; a credential scoped to this zone is safer.
- `credential_version` (String) Change it to connect again with a new `credential_wo` (the connection is replaced: Unrent stores no credential it has not just verified). After an import, setting it replaces nothing.
- `credential_wo` (Map[String], Sensitive, Write-only: never stored in the plan or state) The provider's other fields, write-only, by the names the console's form uses: `token` (Cloudflare, DigitalOcean, Hetzner, Vultr, Linode, Scaleway, Gandi, DNSimple, deSEC); `access_key_id` and `secret_access_key` (Route 53); `endpoint`, `application_key`, `application_secret` and `consumer_key` (OVHcloud); `api_key` and `secret_api_key` (Porkbun); `project_id` and `project_number` (Google Cloud DNS, keyless); `tenant_id`, `subscription_id`, `resource_group` and optionally `client_id` (Azure DNS, keyless). Sent only when the connection is added.
- `federated_connection_id` (String) Keyless providers: the `dnc_…` id the first apply printed with the one-time setup, once that setup has run in your cloud (within 7 days).

### Read-Only

- `account_id` (String)
- `auth_method` (String) `token` or `federated` (keyless).
- `id` (String) `dnc_…`
- `label` (String)
- `last4` (String) The last four characters of the secret, to recognise it (empty for a keyless connection).
- `project_wide` (Bool) The credential reaches more than this zone (acknowledged when it was added).
- `zone` (String) The zone the credential was verified to reach, e.g. `example.com`.

## Who owns each field

| Field | Owner |
|---|---|
| `account_id` | Unrent (read-only: set by the platform, shown in the console) |
| `acknowledge_project_scope` | Terraform |
| `auth_method` | Unrent (read-only: set by the platform, shown in the console) |
| `credential_version` | Terraform |
| `credential_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `dns_provider` | Terraform |
| `federated_connection_id` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `label` | Unrent (read-only: set by the platform, shown in the console) |
| `last4` | Unrent (read-only: set by the platform, shown in the console) |
| `project_wide` | Unrent (read-only: set by the platform, shown in the console) |
| `zone` | Unrent (read-only: set by the platform, shown in the console) |
| `zone_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_dns_connection.example dnc_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_dns_connection.example
  identity = {
    id = "…"
  }
}
```
