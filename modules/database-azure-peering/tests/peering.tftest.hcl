mock_provider "azurerm" {
  # AzureRM validates downstream IDs. Use well-formed mock IDs for each type
  # and verify distinct site placement separately from the generated IDs.
  mock_resource "azurerm_virtual_network" {
    defaults = { id = "/subscriptions/12345678-1234-9876-4563-123456789012/resourceGroups/test/providers/Microsoft.Network/virtualNetworks/mock" }
  }

  mock_resource "azurerm_subnet" {
    defaults = { id = "/subscriptions/12345678-1234-9876-4563-123456789012/resourceGroups/test/providers/Microsoft.Network/virtualNetworks/mock/subnets/database" }
  }

  mock_resource "azurerm_network_security_group" {
    defaults = { id = "/subscriptions/12345678-1234-9876-4563-123456789012/resourceGroups/test/providers/Microsoft.Network/networkSecurityGroups/mock" }
  }
}

variables {
  org_id        = "org_aaaaaaaaaaaaaaaa"
  connection_id = "cni_aaaaaaaaaaaaaaaaaaaa"
  database_port = 5432
  sites = {
    source = { resource_group = "orders-uk", region = "uksouth", cidr = "10.10.1.0/24", ip = "10.10.1.25" }
    target = { resource_group = "orders-nl", region = "westeurope", cidr = "10.20.1.0/24", ip = "10.20.1.25" }
  }
}

run "protected_peering" {
  command = apply

  assert {
    condition = alltrue([
      azurerm_virtual_network.database["source"].name != azurerm_virtual_network.database["target"].name,
      azurerm_virtual_network_peering.source.resource_group_name == var.sites.source.resource_group,
      azurerm_virtual_network_peering.source.virtual_network_name == azurerm_virtual_network.database["source"].name,
      azurerm_virtual_network_peering.source.remote_virtual_network_id == azurerm_virtual_network.database["target"].id,
      azurerm_virtual_network_peering.target.resource_group_name == var.sites.target.resource_group,
      azurerm_virtual_network_peering.target.virtual_network_name == azurerm_virtual_network.database["target"].name,
      azurerm_virtual_network_peering.target.remote_virtual_network_id == azurerm_virtual_network.database["source"].id,
      alltrue([for link in [azurerm_virtual_network_peering.source, azurerm_virtual_network_peering.target] :
        link.allow_virtual_network_access && !link.allow_forwarded_traffic && !link.allow_gateway_transit && !link.use_remote_gateways
      ]),
      alltrue([for site, subnet in azurerm_subnet.database : !subnet.default_outbound_access_enabled &&
        subnet.virtual_network_name == azurerm_virtual_network.database[site].name &&
        subnet.resource_group_name == var.sites[site].resource_group &&
        toset(subnet.address_prefixes) == toset([var.sites[site].cidr]) &&
        azurerm_network_security_group.database[site].resource_group_name == subnet.resource_group_name &&
        azurerm_subnet_network_security_group_association.database[site].subnet_id == subnet.id &&
        azurerm_subnet_network_security_group_association.database[site].network_security_group_id == azurerm_network_security_group.database[site].id
      ]),
    ])
    error_message = "Create two peering directions on dedicated protected subnets. Neither direction may provide transit."
  }

  assert {
    condition = alltrue([
      for site, nsg in azurerm_network_security_group.database : length(nsg.security_rule) == 4 && alltrue([
        for rule in nsg.security_rule :
        rule.access == "Allow" ? rule.priority == 100 && rule.protocol == "Tcp" && rule.destination_port_range == "5432" &&
        rule.source_address_prefix == (rule.direction == "Inbound" ? local.peers[site].ip : var.sites[site].ip) &&
        rule.destination_address_prefix == (rule.direction == "Inbound" ? var.sites[site].ip : local.peers[site].ip) :
        rule.access == "Deny" && rule.priority == 101 &&
        (rule.direction == "Inbound" ? rule.source_address_prefix : rule.destination_address_prefix) == local.peers[site].cidr
      ])
    ])
    error_message = "Allow only the two exact DB hosts on the selected port before denying other peer-network traffic."
  }
}

run "reject_nested_prefixes" {
  command = plan
  variables {
    sites = {
      source = { resource_group = "orders-uk", region = "uksouth", cidr = "10.10.0.0/16", ip = "10.10.1.25" }
      target = { resource_group = "orders-nl", region = "westeurope", cidr = "10.10.1.0/24", ip = "10.10.1.26" }
    }
  }
  expect_failures = [var.sites]
}

run "reject_platform_reserved_endpoint" {
  command = plan
  variables {
    sites = {
      source = { resource_group = "orders-uk", region = "uksouth", cidr = "10.10.1.0/24", ip = "10.10.1.3" }
      target = { resource_group = "orders-nl", region = "westeurope", cidr = "10.20.1.0/24", ip = "10.20.1.25" }
    }
  }
  expect_failures = [var.sites]
}
