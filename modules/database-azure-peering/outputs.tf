output "sites" {
  description = "Placement and network IDs for the static database NICs. Both peerings and subnet policies must be applied first."
  value = {
    for site, spec in var.sites : site => {
      region    = spec.region
      subnet_id = azurerm_subnet.database[site].id
      ip        = spec.ip
    }
  }
  depends_on = [azurerm_virtual_network_peering.target]
}
