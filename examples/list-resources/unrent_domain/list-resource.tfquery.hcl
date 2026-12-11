# terraform query (Terraform 1.14 or later; OpenTofu: unrent export). A www. host routed by its apex is the apex's.
list "unrent_domain" "staging" {
  provider = unrent
  config {
    environment = "staging"
  }
}
