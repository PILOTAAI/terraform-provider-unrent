locals {
  peers = { source = var.sites.target, target = var.sites.source }
  tags  = { "unrent-org" = var.org_id, "unrent-db-connection" = var.connection_id }
}

resource "azurerm_virtual_network" "database" {
  for_each = var.sites

  name                = "unrent-${var.connection_id}-${each.key}"
  resource_group_name = each.value.resource_group
  location            = each.value.region
  address_space       = [each.value.cidr]
  tags                = local.tags
}

resource "azurerm_subnet" "database" {
  for_each = var.sites

  name                            = "database"
  resource_group_name             = azurerm_virtual_network.database[each.key].resource_group_name
  virtual_network_name            = azurerm_virtual_network.database[each.key].name
  address_prefixes                = [each.value.cidr]
  default_outbound_access_enabled = false
}

resource "azurerm_network_security_group" "database" {
  for_each = var.sites

  name                = "${azurerm_virtual_network.database[each.key].name}-nsg"
  resource_group_name = azurerm_virtual_network.database[each.key].resource_group_name
  location            = azurerm_virtual_network.database[each.key].location
  tags                = local.tags

  dynamic "security_rule" {
    for_each = toset(["Inbound", "Outbound"])
    content {
      name                       = "AllowDatabase${security_rule.value}"
      direction                  = security_rule.value
      priority                   = 100
      access                     = "Allow"
      protocol                   = "Tcp"
      source_port_range          = "*"
      destination_port_range     = tostring(var.database_port)
      source_address_prefix      = security_rule.value == "Inbound" ? local.peers[each.key].ip : each.value.ip
      destination_address_prefix = security_rule.value == "Inbound" ? each.value.ip : local.peers[each.key].ip
    }
  }

  dynamic "security_rule" {
    for_each = toset(["Inbound", "Outbound"])
    content {
      name                       = "DenyPeerNetwork${security_rule.value}"
      direction                  = security_rule.value
      priority                   = 101
      access                     = "Deny"
      protocol                   = "*"
      source_port_range          = "*"
      destination_port_range     = "*"
      source_address_prefix      = security_rule.value == "Inbound" ? local.peers[each.key].cidr : "*"
      destination_address_prefix = security_rule.value == "Inbound" ? "*" : local.peers[each.key].cidr
    }
  }
}

resource "azurerm_subnet_network_security_group_association" "database" {
  for_each = var.sites

  subnet_id                 = azurerm_subnet.database[each.key].id
  network_security_group_id = azurerm_network_security_group.database[each.key].id
}

resource "azurerm_virtual_network_peering" "source" {
  name                         = "${var.connection_id}-target"
  resource_group_name          = azurerm_virtual_network.database["source"].resource_group_name
  virtual_network_name         = azurerm_virtual_network.database["source"].name
  remote_virtual_network_id    = azurerm_virtual_network.database["target"].id
  allow_virtual_network_access = true
  allow_forwarded_traffic      = false
  allow_gateway_transit        = false
  use_remote_gateways          = false
  depends_on                   = [azurerm_subnet_network_security_group_association.database]
}

resource "azurerm_virtual_network_peering" "target" {
  name                         = "${var.connection_id}-source"
  resource_group_name          = azurerm_virtual_network.database["target"].resource_group_name
  virtual_network_name         = azurerm_virtual_network.database["target"].name
  remote_virtual_network_id    = azurerm_virtual_network.database["source"].id
  allow_virtual_network_access = true
  allow_forwarded_traffic      = false
  allow_gateway_transit        = false
  use_remote_gateways          = false
  # Azure does not support concurrent changes to the two peering directions.
  depends_on = [azurerm_virtual_network_peering.source]
}
