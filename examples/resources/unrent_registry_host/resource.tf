# Allow a private registry (the organisation's owner).
resource "unrent_registry_host" "acme" {
  host = "registry.example.com"
}
