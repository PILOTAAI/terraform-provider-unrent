# The api service leaves to the internet from the address a partner allowlists, on each of its two servers (each
# server offers only its own addresses: Service → Networking → Outbound address lists them). A policy job: the apply
# prints the approval page and waits for approvers' passkeys; the server's agent checks the address again.
resource "unrent_service_egress" "api_fra" {
  environment = "production"
  service     = unrent_service.api.name
  server_id   = "agt_0123456789abcdefgh"
  ipv4        = "203.0.113.10"
  ipv6        = "2001:db8:10::10" # any spelling of the address; sent in canonical form
  # on_missing = "block" (the default): no outbound traffic while the address is not on the server
}

resource "unrent_service_egress" "api_hel" {
  environment = "production"
  service     = unrent_service.api.name
  server_id   = "agt_1123456789abcdefgh"
  ipv4        = "198.51.100.20"
  on_missing  = "default" # leave by the server's default route while the address is missing
}
