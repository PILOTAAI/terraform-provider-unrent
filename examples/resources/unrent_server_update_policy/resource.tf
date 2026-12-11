# One server's agent-update preferences, over the organisation's (Servers → Agent releases). Needs the owner.
# A canary server takes agent releases first; the database server waits a week after its stage and the build
# server is left to people: it updates only when someone asks (Update on its page, or `unrent server update`).
resource "unrent_server_update_policy" "canary" {
  server_id = "agt_0123456789abcdefgh"
  channel   = "beta"
}

resource "unrent_server_update_policy" "database" {
  server_id  = "agt_1123456789abcdefgh"
  channel    = "stable"
  defer_days = 7
}

resource "unrent_server_update_policy" "builder" {
  server_id = "agt_2123456789abcdefgh"
  automatic = false
}
