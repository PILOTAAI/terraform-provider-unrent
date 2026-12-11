resource "unrent_service_base_spec" "web" {
  project_id = unrent_project.shop.id
  service    = "web"
  port       = 8080

  health = {
    type = "http"
    path = "/health"
  }

  memory_mb   = 512
  isolation   = "standard"
  watch_paths = ["src/**", "package.json"]
}
