output "router" {
  description = "Public IPsec endpoints, BGP peers and exact prefixes for the on-premises router."
  value       = local.router
}

output "linux_router_cloud_init" {
  description = "Non-secret cloud-init data for a new dedicated Ubuntu router. Null when Linux router provisioning is disabled."
  value = var.linux_router == null ? null : "#cloud-config\n${yamlencode({
    write_files = local.router_files
    runcmd = [
      ["systemctl", "daemon-reload"],
      ["systemctl", "stop", "frr.service", "strongswan.service"],
      ["networkctl", "reload"],
      ["systemctl", "enable", "--now", "frr.service", "strongswan.service"],
    ]
  })}"
  precondition {
    condition = var.linux_router == null ? true : try(
      length(distinct(local.router_tunnels[*].endpoint)) == 2 &&
      length(distinct(local.router_tunnels[*].inside_net)) == 2 &&
      alltrue([for tunnel in local.router_tunnels :
        can(cidrnetmask("${tunnel.endpoint}/32")) &&
        cidrhost("${tunnel.endpoint}/32", 0) == tunnel.endpoint &&
        tunnel.aws_inside != tunnel.customer_inside &&
        startswith(tunnel.inside_net, "169.254.") &&
        alltrue([for ip in [tunnel.aws_inside, tunnel.customer_inside] :
          contains([cidrhost(tunnel.inside_net, 1), cidrhost(tunnel.inside_net, 2)], ip)
        ])
      ]),
      false,
    )
    error_message = "AWS must return distinct tunnel endpoints and two disjoint link-local /30s with one usable address on each side."
  }
}
