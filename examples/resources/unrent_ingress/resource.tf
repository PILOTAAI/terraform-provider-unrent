# Your own proxy (in the Docker network "proxy") holds 80/443 and TLS on this server and forwards its hostnames to
# Unrent's ingress. A policy job: the apply waits for approvers' passkeys.
resource "unrent_ingress" "edge_1" {
  server_id    = "agt_0123456789abcdefgh"
  mode         = "external"
  listen_port  = 8480
  network      = "proxy"
  acknowledged = true
}
