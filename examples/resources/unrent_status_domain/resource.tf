# The status page on your own name. Create its `records` (the ownership TXT record and the CNAME to
# status-<slug>.unrent.page) at your DNS provider, e.g. with that provider's Terraform resources; Unrent then claims
# the name and issues its certificate (state: pending, provisioning, active).
resource "unrent_status_domain" "status" {
  host = "status.example.com"
  # The page needs its address (slug) before it can have a custom domain.
  depends_on = [unrent_status_page.this]
}
