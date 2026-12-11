variable "npm_token" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

resource "unrent_service_build" "web" {
  environment = "production"
  service     = "web" # a repository service
  # The watch paths are unrent_service's watch_paths; this resource owns the build secrets only.
  # Read in the Dockerfile with RUN --mount=type=secret,id=NPM_TOKEN; never in the image.
  # Sealed to every server before it leaves this machine; bump build_secrets_version to send new values.
  build_secrets_wo      = { NPM_TOKEN = var.npm_token }
  build_secrets_version = "2026-11-21"
}
