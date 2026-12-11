# Production's servers reach each other's services and databases over WireGuard, and production has an environment
# key (made on this machine, wrapped to each server, never stored): secrets are sealed once to the environment.
# Giving the key to a new server, and rotating it, wait for approvers' passkeys.
resource "unrent_mesh" "production" {
  environment     = "production"
  enabled         = true
  environment_key = true
  key_rotation    = "2026-11" # change it to rotate the key
}
