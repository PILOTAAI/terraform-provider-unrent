variable "umami_admin_password" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

# Umami from the catalog at stats.example.com. Its database and generated secrets are made on the server; the admin
# password is sealed to the server before it leaves this machine (bump secrets_version to send a new one). version
# follows the catalog, so a new version of the template is an upgrade in the next plan; pin a number to hold it.
resource "unrent_template_stack" "stats" {
  environment     = "production"
  name            = "stats"
  template        = "umami"
  version         = data.unrent_template.umami.version
  server_id       = "agt_0123456789abcdefgh"
  domain          = "stats.example.com"
  secrets_wo      = { ADMIN_PASSWORD = var.umami_admin_password }
  secrets_version = "1"
}
