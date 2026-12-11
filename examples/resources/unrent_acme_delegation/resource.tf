# A wildcard certificate for *.example.net without storing a DNS credential at Unrent: create this CNAME at your DNS
# host (e.g. with your DNS provider's own Terraform resource), then route *.example.net with unrent_domain.
resource "unrent_acme_delegation" "example_net" {
  zone = "example.net"
}

output "acme_delegation_record" {
  value = {
    type  = unrent_acme_delegation.example_net.record_type
    name  = unrent_acme_delegation.example_net.record_name
    value = unrent_acme_delegation.example_net.record_value
  }
}
