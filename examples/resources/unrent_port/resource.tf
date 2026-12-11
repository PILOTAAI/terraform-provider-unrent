# This server's public ports: a Minecraft server open to one network, a UDP range for media. A policy job: the apply
# prints the approval page and waits for approvers' passkeys.
resource "unrent_port" "game_1" {
  server_id    = "agt_0123456789abcdefgh"
  acknowledged = true # these ports are reachable from the internet
  ports = [
    { port = 25565, protocol = "tcp", environment = "production", service = "game", target_port = 25565, allow_from = ["203.0.113.0/24"] },
    { port = 30000, port_end = 30099, protocol = "udp", environment = "production", service = "media", target_port = 30000 },
  ]
}
