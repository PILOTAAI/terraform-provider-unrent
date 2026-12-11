# A component that follows a service's health.
resource "unrent_status_component" "web" {
  name     = "Web shop"
  position = 1
  service = {
    environment = "production"
    name        = unrent_service.web.name
  }
}

# A component that probes a verified domain of the organisation.
resource "unrent_status_component" "api" {
  name     = "Public API"
  position = 2
  probe = {
    host = "api.example.com"
    path = "/healthz"
  }
}
