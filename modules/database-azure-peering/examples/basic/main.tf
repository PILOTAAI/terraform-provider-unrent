terraform {
  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "4.57.0"
    }
  }
}

provider "azurerm" {
  features {}
}

# Use two resource groups already managed by the customer's Azure subscription.
module "orders_path" {
  source = "../.."

  org_id        = "org_0123456789abcdef"
  connection_id = "cni_0123456789abcdef0123"
  database_port = 5432
  sites = {
    source = { resource_group = "orders-uk", region = "uksouth", cidr = "10.10.1.0/24", ip = "10.10.1.25" }
    target = { resource_group = "orders-nl", region = "westeurope", cidr = "10.20.1.0/24", ip = "10.20.1.25" }
  }
}

output "database_sites" {
  value = module.orders_path.sites
}
