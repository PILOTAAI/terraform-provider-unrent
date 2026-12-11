variable "cloudflare_tunnel_token" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

# Run a Cloudflare Tunnel on this server, tunnel-only (no inbound ports). The token is sealed on this machine to the
# server's public key; Unrent never sees it. Route hostnames through it with unrent_domain_rules (via = "tunnel").
resource "unrent_tunnel" "edge" {
  server_id          = "agt_0123456789abcdefgh"
  tunnel_token_wo    = var.cloudflare_tunnel_token
  credential_version = "1" # change it to send a new token
  public             = false
}
