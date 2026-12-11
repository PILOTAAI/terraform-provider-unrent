variable "staging_password" {
  type      = string
  sensitive = true
}

# Every rule of the host: a PUT replaces the whole set, so this resource owns them all.
resource "unrent_domain_rules" "shop" {
  host = unrent_domain.shop.host

  redirects = [
    { path = "/blog/*", to = "https://blog.example.com/", append_uri = true },
    { path = "/old-pricing", to = "/pricing", status = 301 },
  ]
  set_headers    = { "X-Frame-Options" = "DENY", "Strict-Transport-Security" = "max-age=31536000" }
  delete_headers = ["Server"]

  # Write-only (Terraform/OpenTofu >= 1.11): sealed here to each server of the service, never in the state.
  basic_auth_username    = "preview"
  basic_auth_password_wo = var.staging_password
  basic_auth_version     = "1" # change it to send a new password

  rate_limit = { requests = 100, window_seconds = 60, burst = 20 }
}

# www redirects everything to the apex (another domain of the same service).
resource "unrent_domain_rules" "www" {
  host        = "www.${unrent_domain.shop.host}"
  redirect_to = unrent_domain.shop.host
}
