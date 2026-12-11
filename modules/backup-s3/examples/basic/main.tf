terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.15.0"
    }
    unrent = {
      source  = "pilotaai/unrent"
      version = "0.2.0"
    }
  }
}

provider "aws" {
  region = "eu-west-2"
}

provider "unrent" {}

# Replace the sample bucket, account and server IDs before applying in your AWS account.
module "orders_archive" {
  source = "../.."

  bucket_name             = "example-customer-orders-archive"
  region                  = "eu-west-2"
  cloudformation_role_arn = "arn:aws:iam::123456789012:role/unrent-backup"
  server_ids              = ["agt_0123456789abcdef", "agt_fedcba9876543210"]
}

output "storage_id" {
  value = module.orders_archive.storage_id
}
