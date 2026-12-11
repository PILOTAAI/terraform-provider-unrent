---
page_title: "unrent_sso Resource - unrent"
subcategory: ""
description: |-
  The organisation's single sign-on and SCIM settings (one per organisation): the email domains it claims, enforcement, the break-glass owners, JIT and group mappings, and SCIM on or off.
---

# unrent_sso (Resource)

The organisation's single sign-on and SCIM settings (one per organisation): the email domains it claims, enforcement, the break-glass owners, JIT and group mappings, and SCIM on or off. Connections are `unrent_sso_connection`. Needs an **owner's** token with the `manage` scope (as in the console, whoever controls a domain claim, enforcement or SCIM controls who signs in as whom). What the console asks of a person stays so: `enforced = true` needs a connection that passed a test sign-in in a browser with its current settings, a verified domain and a break-glass owner with a passkey. Attributes left unset are left as they are. Destroying it turns enforcement off, revokes the SCIM token it set, gives up its domains and clears the break-glass list.

## Example Usage

```terraform
# Needs an owner's token. The SCIM token is made on this machine and never stored.
ephemeral "unrent_scim_token" "okta" {}

resource "unrent_sso" "this" {
  domains              = ["acme.com"]
  breakglass_owner_ids = ["usr_0123456789abcdefghij"]
  jit                  = true
  default_role         = "viewer"
  role_mappings        = [{ group = "engineering", role = "developer" }]

  # Needs a verified domain, an enabled tested connection and a break-glass owner with a passkey.
  enforced = true

  scim_enabled  = true
  scim_token_wo = ephemeral.unrent_scim_token.okta.token
  scim_version  = "1" # change it (and the identity provider's version) to rotate
}

# Publish the TXT record that proves the domain (any DNS provider), e.g. Cloudflare:
#
# resource "cloudflare_dns_record" "sso" {
#   zone_id = var.zone_id
#   name    = "_unrent-challenge.acme.com"
#   type    = "TXT"
#   content = unrent_sso.this.verification_txt_value
#   ttl     = 300
# }
```

## Schema

### Optional

- `breakglass_owner_ids` (Set[String]) Owners (`usr_…`, up to 10) who keep signing in with their passkey while SSO is enforced; each needs a passkey not added in an SSO session.
- `default_role` (String) The role of a member JIT creates when no mapping applies: `admin`, `developer` or `viewer`.
- `domains` (Set[String]) Email domains claimed for SSO (at most 20). Each is verified by a DNS TXT record named `_unrent-challenge.<domain>` with the value `verification_txt_value`; the provider looks for it on every apply that changes this resource. A domain verified by another organisation stays theirs while their record is there.
- `enforced` (Bool) Members sign in only through the identity provider; break-glass owners keep their passkeys. Set last in an apply (turned off first).
- `jit` (Bool) Create members at their first SSO sign-in.
- `project_mappings` (Attributes) Identity-provider group → role in one project.
  - `project_mappings.group` 
  - `project_mappings.project_id` 
  - `project_mappings.role` 
- `role_mappings` (Attributes) Identity-provider group → organisation role.
  - `role_mappings.group` 
  - `role_mappings.role` 
- `scim_enabled` (Bool) SCIM on (a live token; turning it on needs `scim_token_wo`) or off (every SCIM token is revoked; members it provisioned stay).
- `scim_token_wo` (String, Sensitive, Write-only: never stored in the plan or state) The SCIM token the identity provider presents (write-only): `unr_scim_` and 43 base64url characters, made on your machine by the ephemeral `unrent_scim_token`. Sent when SCIM is turned on and whenever `scim_version` changes; Unrent keeps only its SHA-256.
- `scim_version` (String) Change it to send a new `scim_token_wo` (the token this resource set before is revoked). Give the identity provider the same token in the same apply.

### Read-Only

- `id` (String) The organisation id.
- `scim_base_url` (String) The SCIM 2.0 base URL to give the identity provider.
- `scim_credential_id` (String) The SCIM token this resource set (`scim_…`; never its value).
- `verification_txt_value` (String) The value of every domain's `_unrent-challenge.<domain>` TXT record (the same for all domains of the organisation).
- `verified_domains` (Set[String]) The domains whose TXT record was found.

## Who owns each field

| Field | Owner |
|---|---|
| `breakglass_owner_ids` | Terraform when set; left as it is (the console's or the default) when not |
| `default_role` | Terraform when set; left as it is (the console's or the default) when not |
| `domains` | Terraform when set; left as it is (the console's or the default) when not |
| `enforced` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `jit` | Terraform when set; left as it is (the console's or the default) when not |
| `project_mappings` | Terraform when set; left as it is (the console's or the default) when not |
| `role_mappings` | Terraform when set; left as it is (the console's or the default) when not |
| `scim_base_url` | Unrent (read-only: set by the platform, shown in the console) |
| `scim_credential_id` | Unrent (read-only: set by the platform, shown in the console) |
| `scim_enabled` | Terraform when set; left as it is (the console's or the default) when not |
| `scim_token_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `scim_version` | Terraform |
| `verification_txt_value` | Unrent (read-only: set by the platform, shown in the console) |
| `verified_domains` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- What the console asks of a person stays so: `enforced = true` needs a connection that passed a test sign-in in a browser with its current settings, a verified domain and a break-glass owner with a passkey.
- `breakglass_owner_ids`: Owners (`usr_…`, up to 10) who keep signing in with their passkey while SSO is enforced; each needs a passkey not added in an SSO session.
- `enforced`: Members sign in only through the identity provider; break-glass owners keep their passkeys.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_sso.example sso
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_sso.example
  identity = {
    id = "…"
  }
}
```
