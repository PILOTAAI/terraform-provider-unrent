# From an image: two containers on its server, autoscaled up to four, in the strict isolation profile.
resource "unrent_service" "web" {
  environment       = "production"
  name              = "web"
  server_id         = "agt_0123456789abcdefgh"
  image             = "ghcr.io/acme/web:1.4.2"
  port              = 8080
  health_check_path = "/healthz"
  replicas          = 2
  autoscale = {
    min    = 2
    max    = 4
    cpu_up = 70
  }
  isolation = "strict"
}

# From a private registry (see unrent_registry_credential), on a GPU.
resource "unrent_service" "inference" {
  environment            = "production"
  name                   = "inference"
  server_id              = "agt_0123456789abcdefgh"
  image                  = "registry.example.com/acme/inference:2.0"
  registry_credential_id = unrent_registry_credential.acme.id
  port                   = 8000
  gpu = {
    count        = "1"
    capabilities = ["compute", "utility"]
  }
}

# Built from a GitHub repository (the GitHub App installed, and your GitHub account connected in the console),
# rebuilt only when a push touches services/api, with Railpack.
resource "unrent_service" "api" {
  environment = "production"
  name        = "api"
  server_id   = "agt_0123456789abcdefgh"
  port        = 3000
  repository = {
    type            = "github"
    installation_id = data.unrent_source_connection.github.installation_id # examples/data-sources/unrent_source_connection
    repo_id         = "98765432"
    branch          = "main"
    root_dir        = "services/api"
  }
  watch_paths = ["services/api/**"]
  builder     = "railpack"
}
