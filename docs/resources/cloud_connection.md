---
page_title: "unrent_cloud_connection Resource - unrent"
subcategory: ""
description: |-
  A cloud account Unrent creates servers in (Settings → Providers).
---

# unrent_cloud_connection (Resource)

A cloud account Unrent creates servers in (Settings → Providers). Hetzner, DigitalOcean, Vultr, Linode, Scaleway and UpCloud connect with an API key (`api_key_wo`, write-only: sent once, checked against the vendor, kept by Unrent only encrypted, never returned and never in the plan or the state). AWS, Lightsail, Google Cloud and Azure connect without a key (`credential = "federated"`, the default): the connection starts `pending`, `aws` / `gcp` / `azure` hold the trust to create with your own `aws`, `google` or `azurerm` provider, and `unrent_cloud_connection_verification` proves it. A stored key for those clouds, or OVHcloud's service account, goes in `api_key_wo` with `credential = "stored_key"`. Renaming changes it in place; any other change is a new connection (and replaces the `unrent_server`s that use it). Needs an org admin.

## Example Usage

```terraform
variable "hcloud_api_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

# By API key (Hetzner, DigitalOcean, Vultr, Linode, Scaleway, UpCloud): write-only, checked against the cloud, kept by
# Unrent only encrypted, never in the plan or the state.
resource "unrent_cloud_connection" "hetzner" {
  cloud           = "hetzner"
  name            = "Production project"
  api_key_wo      = var.hcloud_api_key
  api_key_version = "1" # a new key is a new connection
}

# AWS without a key: Unrent's OIDC issuer is trusted by a role your own aws provider creates from `aws`:
#
#   resource "aws_iam_openid_connect_provider" "unrent" {
#     url            = unrent_cloud_connection.aws.aws.oidc_provider_url
#     client_id_list = unrent_cloud_connection.aws.aws.oidc_client_ids
#   }
#   resource "aws_iam_role" "unrent" {
#     name               = unrent_cloud_connection.aws.aws.role_name
#     assume_role_policy = unrent_cloud_connection.aws.aws.assume_role_policy
#     tags               = unrent_cloud_connection.aws.aws.tags
#   }
#   resource "aws_iam_role_policy" "unrent" {
#     role   = aws_iam_role.unrent.id
#     name   = unrent_cloud_connection.aws.aws.role_policy_name
#     policy = unrent_cloud_connection.aws.aws.role_policy
#   }
#
# then unrent_cloud_connection_verification proves it (Google Cloud: `gcp`; Azure: `azure`).
resource "unrent_cloud_connection" "aws" {
  cloud      = "aws"
  name       = "AWS production"
  account_id = "123456789012"
  regions    = ["eu-central-1"]
}
```

## Schema

### Required

- `cloud` (String) `hetzner`, `digitalocean`, `vultr`, `linode`, `scaleway`, `upcloud` (an API key); `aws`, `lightsail`, `gcp`, `azure` (federated, or a stored key); `ovh` (a stored key).
- `name` (String) 1 to 64 letters, digits, spaces, dots, dashes or underscores. Changes in place.

### Optional

- `account_id` (String) AWS and Lightsail: the 12-digit account id (federated).
- `api_key_version` (String) Change it to connect with a new key: that is a new connection (and new servers). Setting it for the first time after an import changes nothing.
- `api_key_wo` (String, Sensitive, Write-only: never stored in the plan or state) The API key (write-only), sent only when the connection is created. Its shape is checked at plan time, without showing it. For a stored key, what the vendor issues (an IAM access key as JSON `{"access_key_id","secret_access_key"}`, a service-account key JSON, a client secret, OVHcloud's `{"client_id","client_secret"}`).
- `client_id` (String) Azure with a stored key: the app registration's client id. A federated connection takes the managed identity's client id in `unrent_cloud_connection_verification`.
- `credential` (String) `token` (an API key: the clouds with keys), `federated` (no key stored: the default for AWS, Lightsail, Google Cloud and Azure) or `stored_key` (a key for those clouds, only if you choose it; OVHcloud's only kind).
- `project_id` (String) Scaleway: the Project id servers are created in (kept inside the encrypted key). Google Cloud: the project id.
- `project_number` (String) Google Cloud: the project number (federated).
- `regions` (List[String]) AWS and Lightsail: 1 to 4 regions, e.g. `["eu-central-1"]`.
- `resource_group` (String) Azure: the resource group servers are created in.
- `subscription_id` (String) Azure: the subscription id.
- `tenant_id` (String) Azure: the tenant id.

### Read-Only

- `api_key_last4` (String) The last four characters of the key; empty for a federated connection.
- `aws` (Attributes) AWS and Lightsail, federated: an `aws_iam_openid_connect_provider` (`url`, `client_id_list`; skip it if the account already has one for this issuer) and an `aws_iam_role` with `assume_role_policy` and an `aws_iam_role_policy` (`role_policy_name`, `role_policy`: least privilege on resources tagged for this organisation).
  - `aws.assume_role_policy` JSON: trusts only this connection's subject and audience.
  - `aws.oidc_client_ids` The audience: `["sts.amazonaws.com"]`.
  - `aws.oidc_provider_arn` The OIDC provider's ARN in your account.
  - `aws.oidc_provider_url` The issuer URL.
  - `aws.role_arn` The role's ARN.
  - `aws.role_name` The role's name (Unrent assumes exactly this role).
  - `aws.role_policy` JSON: the permissions Unrent uses.
  - `aws.role_policy_name` The inline policy's name.
  - `aws.tags` Tags to put on the role and the OIDC provider.
- `azure` (Attributes) Azure, federated: an `azurerm_user_assigned_identity` (`identity_name`), an `azurerm_federated_identity_credential` (`issuer`, `subject`, `audience`) and an `azurerm_role_assignment` on the resource group per `role_definition_ids` (Virtual Machine Contributor, Network Contributor). Pass the identity's `client_id` to `unrent_cloud_connection_verification`.
  - `azure.audience` `api://AzureADTokenExchange`.
  - `azure.identity_name` The managed identity's name.
  - `azure.issuer` The issuer URL.
  - `azure.role_definition_ids` Built-in role ids to assign on the resource group.
  - `azure.subject` This connection's subject.
- `gcp` (Attributes) Google Cloud, federated: a `google_iam_workload_identity_pool`, a `google_iam_workload_identity_pool_provider` (`issuer_uri`, `attribute_mapping`, `attribute_condition`), a `google_project_iam_custom_role` (`role_id`, `permissions`) and a `google_project_iam_member` for `member`.
  - `gcp.attribute_condition` Only this connection's subject.
  - `gcp.attribute_mapping` `google.subject = assertion.sub`.
  - `gcp.issuer_uri` The issuer URL.
  - `gcp.member` The federated principal to grant the role to.
  - `gcp.permissions` Exactly the Compute Engine permissions Unrent calls.
  - `gcp.role_id` The custom role's id.
  - `gcp.workload_identity_pool_id` The pool id.
  - `gcp.workload_identity_pool_provider_id` The OIDC provider id in the pool.
- `id` (String) `pcn_…`
- `oidc_issuer` (String) Federated: Unrent's OIDC issuer for this organisation, which your cloud trusts.
- `oidc_subject` (String) Federated: the subject Unrent's tokens carry for this connection (`org:<org>:conn:<pcn>`): trust exactly this one.
- `status` (String) `ok`, `pending` (a federated connection not verified yet) or `invalid` (the cloud refused the key).

## Who owns each field

| Field | Owner |
|---|---|
| `account_id` | Terraform |
| `api_key_last4` | Unrent (read-only: set by the platform, shown in the console) |
| `api_key_version` | Terraform |
| `api_key_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `aws` | Unrent (read-only: set by the platform, shown in the console) |
| `azure` | Unrent (read-only: set by the platform, shown in the console) |
| `client_id` | Terraform |
| `cloud` | Terraform |
| `credential` | Terraform when set; left as it is (the console's or the default) when not |
| `gcp` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `name` | Terraform |
| `oidc_issuer` | Unrent (read-only: set by the platform, shown in the console) |
| `oidc_subject` | Unrent (read-only: set by the platform, shown in the console) |
| `project_id` | Terraform |
| `project_number` | Terraform |
| `regions` | Terraform |
| `resource_group` | Terraform |
| `status` | Unrent (read-only: set by the platform, shown in the console) |
| `subscription_id` | Terraform |
| `tenant_id` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_cloud_connection.example pcn_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_cloud_connection.example
  identity = {
    id = "…"
  }
}
```
