variable "connection" {
  description = "One database path, its dedicated AWS subnet route table, and the on-premises BGP gateway. Supply only public metadata."
  type = object({
    org_id                   = string
    connection_id            = string
    region                   = string
    vpc_id                   = string
    subnet_id                = string
    vpc_route_table_id       = string
    aws_private_ip           = string
    onprem_private_ip        = string
    customer_gateway_ip      = string
    customer_bgp_asn         = number
    customer_certificate_arn = string
  })

  validation {
    condition = alltrue([
      can(regex("^org_[0-9a-z]{12,32}$", var.connection.org_id)),
      can(regex("^cni_[0-9a-f]{20}$", var.connection.connection_id)),
      can(regex("^[a-z]{2}(-[a-z0-9]+)+-[1-9][0-9]*$", var.connection.region)),
      can(regex("^vpc-([0-9a-f]{8}|[0-9a-f]{17})$", var.connection.vpc_id)),
      can(regex("^subnet-([0-9a-f]{8}|[0-9a-f]{17})$", var.connection.subnet_id)),
      can(regex("^rtb-([0-9a-f]{8}|[0-9a-f]{17})$", var.connection.vpc_route_table_id)),
    ])
    error_message = "Provide exact Unrent organisation and connection IDs and AWS region, VPC, subnet and route table IDs."
  }

  validation {
    condition = var.connection.aws_private_ip != var.connection.onprem_private_ip && alltrue([
      for addr in [var.connection.aws_private_ip, var.connection.onprem_private_ip] :
      try(cidrhost("${addr}/32", 0) == addr && can(cidrnetmask("${addr}/32")), false) &&
      can(regex("^(10\\.|172\\.(1[6-9]|2[0-9]|3[01])\\.|192\\.168\\.)", addr))
    ])
    error_message = "Use distinct RFC 1918 IPv4 host addresses for the AWS and on-premises endpoints."
  }

  validation {
    condition = (
      try(cidrhost("${var.connection.customer_gateway_ip}/32", 0) == var.connection.customer_gateway_ip && can(cidrnetmask("${var.connection.customer_gateway_ip}/32")), false) &&
      !can(regex("^(0\\.|10\\.|100\\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])\\.|127\\.|169\\.254\\.|172\\.(1[6-9]|2[0-9]|3[01])\\.|192\\.(0\\.(0|2)\\.|168\\.)|198\\.(18\\.|19\\.|51\\.100\\.)|203\\.0\\.113\\.|22[4-9]\\.|23[0-9]\\.|24[0-9]\\.|25[0-5]\\.)", var.connection.customer_gateway_ip)) &&
      floor(var.connection.customer_bgp_asn) == var.connection.customer_bgp_asn &&
      var.connection.customer_bgp_asn >= 64513 && var.connection.customer_bgp_asn <= 65534 &&
      can(regex("^arn:aws:acm:[a-z0-9-]+:[0-9]{12}:certificate/[0-9a-f-]{36}$", var.connection.customer_certificate_arn))
    )
    error_message = "Supply the router's public IPv4 address, a private ASN from 64513 through 65534, and an ACM private certificate ARN."
  }
}

variable "linux_router" {
  description = "Optional provisioning for a dedicated Ubuntu router with direct or routed LAN access to the on-premises database and pre-installed certificate files."
  type = object({
    lan_interface           = string
    lan_next_hop            = optional(string)
    lan_backup              = optional(object({ interface = string, next_hop = string }))
    database_port           = number
    customer_certificate_id = string
    aws_certificate_ids     = tuple([string, string])
  })
  default = null
  validation {
    condition = var.linux_router == null ? true : try(
      alltrue([for iface in compact([var.linux_router.lan_interface, try(var.linux_router.lan_backup.interface, null)]) :
        can(regex("^[A-Za-z][A-Za-z0-9_-]{0,14}$", iface)) &&
        !contains(["lo", "unrentvpn1", "unrentvpn2", "null0", "blackhole", "reject", "tag", "table", "vrf", "nexthop-vrf"], lower(iface))
      ]) && var.linux_router.lan_interface != null && var.linux_router.lan_interface != "" &&
      var.linux_router.database_port >= 1 && var.linux_router.database_port <= 65535 &&
      var.linux_router.database_port == floor(var.linux_router.database_port) &&
      alltrue([for id in concat([trimprefix(var.linux_router.customer_certificate_id, "CN=")], var.linux_router.aws_certificate_ids) :
        length(id) <= 253 && can(regex("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$", id)) &&
        !can(cidrnetmask("${id}/32"))
      ]),
      false,
    )
    error_message = "Supply a dedicated on-link LAN interface, one TCP port, an exact customer DNS identity (optionally prefixed with CN=), and the exact DNS-shaped common name from each AWS certificate."
  }
  validation {
    condition = var.linux_router == null ? true : try(alltrue([
      for gateway in [var.linux_router.lan_next_hop, try(var.linux_router.lan_backup.next_hop, null)] :
      gateway == null ? true : (
        cidrhost("${gateway}/32", 0) == gateway &&
        can(regex("^(10\\.|172\\.(1[6-9]|2[0-9]|3[01])\\.|192\\.168\\.)", gateway)) &&
        gateway != var.connection.onprem_private_ip
      )
    ]), false)
    error_message = "Each optional LAN gateway must be an RFC 1918 IPv4 host address distinct from the on-premises database address."
  }
  validation {
    condition = try(var.linux_router.lan_backup, null) == null ? true : try(
      var.linux_router.lan_backup.interface != null && var.linux_router.lan_backup.interface != "" &&
      var.linux_router.lan_backup.interface != var.linux_router.lan_interface &&
      var.linux_router.lan_backup.next_hop != null &&
      var.linux_router.lan_backup.next_hop != var.linux_router.lan_next_hop,
      false,
    )
    error_message = "The standby LAN requires a distinct interface and a distinct private gateway address."
  }
}

variable "tunnel_inside_cidrs" {
  description = "Optional fixed BGP session subnets chosen before provisioning the AWS VPN. AWS selects them when omitted."
  type        = tuple([string, string])
  default     = null
  validation {
    condition = var.tunnel_inside_cidrs == null ? true : try(
      length(distinct(var.tunnel_inside_cidrs)) == 2 &&
      alltrue([for cidr in var.tunnel_inside_cidrs :
        "${cidrhost(cidr, 0)}/30" == cidr &&
        startswith(cidr, "169.254.") &&
        !contains(["169.254.0.0/30", "169.254.1.0/30", "169.254.2.0/30", "169.254.3.0/30", "169.254.4.0/30", "169.254.5.0/30", "169.254.169.252/30"], cidr)
      ]),
      false,
    )
    error_message = "Choose two distinct AWS-assignable link-local /30s for the BGP sessions."
  }
}
