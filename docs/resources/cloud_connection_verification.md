---
page_title: "unrent_cloud_connection_verification Resource - unrent"
subcategory: ""
description: |-
  Verifies a federated `unrent_cloud_connection` (AWS, Lightsail, Google Cloud, Azure) once its trust exists in your cloud: Unrent exchanges a token and makes a read call.
---

# unrent_cloud_connection_verification (Resource)

Verifies a federated `unrent_cloud_connection` (AWS, Lightsail, Google Cloud, Azure) once its trust exists in your cloud: Unrent exchanges a token and makes a read call. Put `depends_on` on the cloud resources that create the trust. When the connection is not `ok` any more (the trust was removed), the next plan verifies again. Destroying it changes nothing in Unrent. Needs an org admin.

## Example Usage

```terraform
# After the trust exists in AWS (aws_iam_role_policy.unrent and the rest, see unrent_cloud_connection), Unrent checks it.
resource "unrent_cloud_connection_verification" "aws" {
  connection_id = unrent_cloud_connection.aws.id
  # depends_on = [aws_iam_role_policy.unrent]
}
```

## Schema

### Required

- `connection_id` (String) The federated connection (`pcn_…`).

### Optional

- `client_id` (String) Azure: the managed identity's client id (`azurerm_user_assigned_identity.<name>.client_id`).

### Read-Only

- `status` (String) The connection's status after the check: `ok`.

## Who owns each field

| Field | Owner |
|---|---|
| `client_id` | Terraform |
| `connection_id` | Terraform |
| `status` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_cloud_connection_verification.example pcn_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_cloud_connection_verification.example
  identity = {
    connection_id = "…"
  }
}
```
