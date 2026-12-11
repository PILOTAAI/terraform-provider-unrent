# One status page per organisation.
resource "unrent_status_page" "this" {
  slug        = "acme"
  title       = "Acme status"
  description = "Live status of Acme's services."
  enabled     = true
}
