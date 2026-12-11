resource "unrent_domain" "shop" {
  environment = "production"
  service     = unrent_service.web.name
  host        = "shop.example.com"
  www         = true
  # Optional: Unrent creates the records below in example.com through this connection.
  dns_connection_id = unrent_dns_connection.example_com.id
}

# The records to create at your DNS provider: the ownership TXT record, then A/AAAA (or a CNAME).
output "shop_dns_records" {
  value = unrent_domain.shop.records
}
