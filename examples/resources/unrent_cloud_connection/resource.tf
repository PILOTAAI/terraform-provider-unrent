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
