output "connection_id" {
  description = "The Hetzner connection (pcn_…), the one created here or the one given; pass it to more servers."
  value       = local.connection_id
}

output "server_id" {
  description = "The server's id in Unrent once it joined (agt_…), the server_id of services, databases and other resources."
  value       = unrent_server.this.agent_id
}

output "id" {
  description = "The provisioned server's id (psv_…)."
  value       = unrent_server.this.id
}

output "ipv4" {
  description = "Its public IPv4 address."
  value       = unrent_server.this.ipv4
}

output "ipv6" {
  description = "Its public IPv6 network."
  value       = unrent_server.this.ipv6
}

output "monthly_price" {
  description = "Hetzner's monthly list price of server_type in location when it was planned, with its currency."
  value       = "${unrent_server.this.monthly_price} ${unrent_server.this.currency}"
}
