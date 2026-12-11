---
page_title: "unrent_sso_connection Resource - unrent"
subcategory: ""
description: |-
  An OpenID Connect or SAML connection to the organisation's identity provider (at most 5).
---

# unrent_sso_connection (Resource)

An OpenID Connect or SAML connection to the organisation's identity provider (at most 5). Needs an **owner's** token with the `manage` scope. It starts disabled: an owner passes a **test sign-in in a browser** (Settings → Single sign-on → Test) with its current settings, then `enabled = true` applies; any change to how sign-in works makes a new `version` and turns it off until it is tested again, as in the console. The OIDC client secret is write-only (kept by Unrent only sealed, never returned). Enforcement, domains and SCIM are `unrent_sso`'s.

## Example Usage

```terraform
variable "okta_client_secret" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Added disabled. An owner then passes a test sign-in in a browser (Settings → Single sign-on → Test),
# and enabled = true applies. A change to how sign-in works turns it off until it is tested again.
resource "unrent_sso_connection" "okta" {
  protocol              = "oidc"
  idp                   = "okta"
  name                  = "Okta"
  issuer                = "https://acme.okta.com"
  client_id             = "0oa1b2c3d4e5f6g7h8i9"
  client_secret_wo      = var.okta_client_secret
  client_secret_version = "1" # change it to send a new secret
  enabled               = false
}

# Register this redirect URI at the identity provider.
output "okta_redirect_uri" {
  value = unrent_sso_connection.okta.redirect_uri
}
```

## Schema

### Required

- `idp` (String) `okta`, `entra`, `google`, `auth0`, `keycloak`, `zitadel`, `authentik` or `generic` (sets the default claim names).
- `name` (String) 1–64 characters.
- `protocol` (String) `oidc` or `saml`.

### Optional

- `auth` (String) OIDC: `client_secret_basic` (default), `client_secret_post` or `none`.
- `certs` (List[String]) SAML: one to three signing certificates (PEM). Sent when they change; Unrent keeps their DER, so the state keeps the configuration's text.
- `client_id` (String) OIDC: the client id.
- `client_secret_version` (String) Change it to send a new `client_secret_wo` (a new version: test and enable again).
- `client_secret_wo` (String, Sensitive, Write-only: never stored in the plan or state) OIDC: the client secret (write-only). Sent on create and whenever `client_secret_version` changes; kept by Unrent only sealed, never returned. Not needed with `auth = "none"`.
- `email_attribute` (String) SAML: the attribute with the email.
- `email_claim` (String) OIDC: the claim with the email (default per `idp`).
- `enabled` (Bool) Sign-in through it is on. Applies only after a test sign-in passed with the current settings (an owner, in a browser); a new connection is added with `false` (it cannot have been tested yet).
- `groups_attribute` (String) SAML: the attribute with the groups.
- `groups_claim` (String) OIDC: the claim with the groups (for the mappings of `unrent_sso`).
- `idp_entity_id` (String) SAML: the identity provider's entity id.
- `issuer` (String) OIDC: the issuer (`https://`; its discovery document is fetched when it is set).
- `name_attribute` (String) SAML: the attribute with the display name.
- `name_claim` (String) OIDC: the claim with the display name.
- `name_id_format` (String) SAML: the NameID format URN.
- `scopes` (List[String]) OIDC: the scopes asked for (`openid` is always first).
- `sso_url` (String) SAML: the identity provider's sign-in URL (`https://`).
- `subject_attribute` (String) SAML: the attribute with the stable subject.

### Read-Only

- `acs_url` (String) SAML: the assertion consumer service URL.
- `entity_id` (String) SAML: the service provider entity id to give the identity provider.
- `id` (String) `ssoc_…`
- `metadata_url` (String) SAML: the service provider metadata URL.
- `redirect_uri` (String) OIDC: the redirect URI to register at the identity provider.
- `tested` (Bool) A test sign-in passed with the current settings.
- `version` (Number) Goes up with every change to how sign-in works.

## Who owns each field

| Field | Owner |
|---|---|
| `acs_url` | Unrent (read-only: set by the platform, shown in the console) |
| `auth` | Terraform when set; left as it is (the console's or the default) when not |
| `certs` | Terraform |
| `client_id` | Terraform |
| `client_secret_version` | Terraform |
| `client_secret_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `email_attribute` | Terraform when set; left as it is (the console's or the default) when not |
| `email_claim` | Terraform when set; left as it is (the console's or the default) when not |
| `enabled` | Terraform when set; left as it is (the console's or the default) when not |
| `entity_id` | Unrent (read-only: set by the platform, shown in the console) |
| `groups_attribute` | Terraform when set; left as it is (the console's or the default) when not |
| `groups_claim` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `idp` | Terraform |
| `idp_entity_id` | Terraform |
| `issuer` | Terraform |
| `metadata_url` | Unrent (read-only: set by the platform, shown in the console) |
| `name` | Terraform |
| `name_attribute` | Terraform when set; left as it is (the console's or the default) when not |
| `name_claim` | Terraform when set; left as it is (the console's or the default) when not |
| `name_id_format` | Terraform when set; left as it is (the console's or the default) when not |
| `protocol` | Terraform |
| `redirect_uri` | Unrent (read-only: set by the platform, shown in the console) |
| `scopes` | Terraform when set; left as it is (the console's or the default) when not |
| `sso_url` | Terraform |
| `subject_attribute` | Terraform when set; left as it is (the console's or the default) when not |
| `tested` | Unrent (read-only: set by the platform, shown in the console) |
| `version` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_sso_connection.example ssoc_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_sso_connection.example
  identity = {
    id = "…"
  }
}
```
