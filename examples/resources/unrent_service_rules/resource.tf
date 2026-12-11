# Only api may reach the database on 5432; worker may reach api on 8080 and its admin range; nothing else between
# the environment's containers (the ingress, public ports, linked databases and the mesh keep working: built in).
# Start with mode = "observe" to see in the console what enforce would block, then switch to "enforce": both narrow
# what passes, so they apply without approval. Adding a rule or a port later opens a path: the apply prints the
# approval page and waits for approvers' passkeys.
resource "unrent_service_rules" "production" {
  environment = "production"
  mode        = "enforce"

  rule {
    from     = "api"
    to       = "postgres_main"
    to_type  = "database"
    protocol = "tcp"
    ports    = ["5432"]
  }

  rule {
    from     = "worker"
    to       = "api"
    protocol = "tcp"
    ports    = ["8080", "9000-9010"]
  }
}
