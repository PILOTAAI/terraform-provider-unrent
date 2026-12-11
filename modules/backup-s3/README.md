# Customer-owned AWS S3 archive

This module provisions a private, versioned AWS S3 bucket, a separate prefix-scoped IAM user for each enrolled server,
and the corresponding Unrent storage targets. All servers use the same destination and storage ID. A member can lose
its own credential without changing other members' credentials.

Use Terraform or OpenTofu 1.11 or later and the Unrent provider 0.2.0. The module uses the organisation-bound credential
format. Until that provider version is published, test with a provider binary built from the same source revision.
Configure the `aws` and `unrent` providers in your root module. AWS needs a customer-owned CloudFormation service role
with access to create the archive and its narrowly scoped identities and secrets. The workspace's AWS identity needs
permission to pass that role and read the generated secret versions in the selected region.

```hcl
module "orders_archive" {
  source = "./modules/backup-s3"

  bucket_name             = "example-customer-orders-archive"
  region                  = "eu-west-2"
  cloudformation_role_arn = "arn:aws:iam::123456789012:role/unrent-backup"
  server_ids              = ["agt_0123456789abcdef", "agt_fedcba9876543210"]
}
```

Set up the organisation's backup encryption on every enrolled server first. Each storage installation requires an
Unrent passkey approval and a successful agent write/read/delete probe. Use the module's `storage_id` when selecting the
archive or adding it as a backup replica. The module creates storage and tests access. Use the database protection
workflow to configure schedules and run a recovery drill.

CloudFormation passes each generated credential to AWS Secrets Manager through resource references and returns only its
ARN. Terraform and OpenTofu fetch the credential through an ephemeral resource and pass it to the Unrent provider's
write-only fields. The provider seals it to the assigned server. State and saved plans carry the ARN and archive
metadata. Keep provider debug logging off during credential installation.

S3 versioning retains deleted and overwritten data. The agent sees current objects and cannot purge old versions.
The bucket and its TLS-only policy are retained by CloudFormation. Set retention and expiry rules after qualifying
restores. Detach or move a database before removing a server from this archive.

## Rotate a server credential

With current agents and provider 0.2.0, increase that server's entry in `credential_generations` from its current
value. The default is zero. Review and apply the full configuration with the state lock held. The plan creates the
new credential stack first, updates the existing Unrent storage target through passkey approval, and retires the
old stack after the agent verifies access. A rejected probe keeps the old agent configuration and blocks stack
retirement. Targeting only the CloudFormation resource skips the Unrent verification dependency.

Run the deployment in an authorised AWS lab before relying on it for production recovery or residency evidence.

Run `terraform test` or `tofu test` in this directory for mock plan tests covering the archive policy, user scope, and
rejection of unsafe inputs. Run `python3 tests/rotation_e2e.py <terraform-or-tofu> <mirror-cli-config>`
to exercise full applies against loopback AWS and Unrent fixtures. The fixture checks the saved plan and state
for plaintext credentials and checks stack ordering across failure and retry.

[AWS S3 security guidance](https://docs.aws.amazon.com/AmazonS3/latest/userguide/security-best-practices.html) ·
[CloudFormation IAM access key references](https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-resource-iam-accesskey.html) ·
[AWS provider ephemeral secret version](https://registry.terraform.io/providers/hashicorp/aws/6.15.0/docs/ephemeral-resources/secretsmanager_secret_version)
