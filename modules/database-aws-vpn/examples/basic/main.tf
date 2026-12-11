terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.15.0"
    }
  }
}

provider "aws" {
  region = "eu-west-2"
}

# Replace the sample identities and addresses with details from your authorised lab.
module "orders_site" {
  source = "../.."

  linux_router = var.linux_router

  connection = {
    org_id                   = "org_0123456789abcdef"
    connection_id            = "cni_0123456789abcdef0123"
    region                   = "eu-west-2"
    vpc_id                   = "vpc-0123456789abcdef0"
    subnet_id                = "subnet-0123456789abcdef0"
    vpc_route_table_id       = "rtb-0123456789abcdef0"
    aws_private_ip           = "10.10.40.10"
    onprem_private_ip        = "10.20.40.10"
    customer_gateway_ip      = var.customer_gateway_ip
    customer_bgp_asn         = 64513
    customer_certificate_arn = "arn:aws:acm:eu-west-2:123456789012:certificate/00000000-0000-0000-0000-000000000000"
  }
}

variable "customer_gateway_ip" {
  description = "Fixed public IPv4 address of the router."
  type        = string
}

variable "linux_router" {
  description = "Optional dedicated Ubuntu router settings. Supply AWS certificate common names after the VPN exists."
  type = object({
    lan_interface           = string
    database_port           = number
    customer_certificate_id = string
    aws_certificate_ids     = tuple([string, string])
  })
  default = null
}

output "router" {
  value = module.orders_site.router
}

output "linux_router_cloud_init" {
  value = module.orders_site.linux_router_cloud_init
}
