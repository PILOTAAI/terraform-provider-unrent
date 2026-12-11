# The plan checks the choices against Hetzner's live lists and shows the monthly price. Destroying it waits for an
# approver's passkey in the console.
resource "unrent_server" "web" {
  connection_id = unrent_cloud_connection.hetzner.id
  name          = "web-1"
  location      = "fsn1"
  server_type   = "cx23"
  image         = "ubuntu-24.04"
}

output "web_monthly_price" {
  value = "${unrent_server.web.monthly_price} ${unrent_server.web.currency}"
}
