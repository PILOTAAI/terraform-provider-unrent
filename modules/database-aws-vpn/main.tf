data "aws_caller_identity" "current" {}

data "aws_vpc" "database" {
  id     = var.connection.vpc_id
  region = var.connection.region
}

data "aws_subnet" "database" {
  id     = var.connection.subnet_id
  region = var.connection.region
}

data "aws_route_table" "database" {
  route_table_id = var.connection.vpc_route_table_id
  region         = var.connection.region
}

locals {
  account     = data.aws_caller_identity.current.account_id
  aws_host    = "${var.connection.aws_private_ip}/32"
  onprem_host = "${var.connection.onprem_private_ip}/32"
  vpc_ranges  = distinct(concat([data.aws_vpc.database.cidr_block], data.aws_vpc.database.cidr_block_associations[*].cidr_block))
  subnet_mask = split("/", data.aws_subnet.database.cidr_block)[1]
  tags        = { "unrent-org" = var.connection.org_id, "unrent-db-connection" = var.connection.connection_id }
}

resource "aws_ec2_transit_gateway" "database" {
  region                             = var.connection.region
  amazon_side_asn                    = 64512
  default_route_table_association    = "disable"
  default_route_table_propagation    = "disable"
  security_group_referencing_support = "disable"
  vpn_ecmp_support                   = "disable"
  tags                               = local.tags

  lifecycle {
    precondition {
      condition = try(
        data.aws_vpc.database.owner_id == local.account && data.aws_subnet.database.owner_id == local.account &&
        data.aws_route_table.database.owner_id == local.account && data.aws_subnet.database.vpc_id == var.connection.vpc_id &&
        data.aws_route_table.database.vpc_id == var.connection.vpc_id && data.aws_route_table.database.route_table_id != data.aws_vpc.database.main_route_table_id &&
        length(data.aws_route_table.database.associations) == 1 && !one(data.aws_route_table.database.associations).main &&
        one(data.aws_route_table.database.associations).subnet_id == var.connection.subnet_id &&
        contains([null, ""], one(data.aws_route_table.database.associations).gateway_id) &&
        alltrue([for key, value in local.tags : lookup(data.aws_route_table.database.tags, key, "") == value]),
        false,
      )
      error_message = "The VPC, subnet and route table must belong to this AWS account. Use a tagged, non-main route table with exactly one association to the endpoint subnet."
    }
    precondition {
      condition = try(
        cidrhost("${var.connection.aws_private_ip}/${local.subnet_mask}", 0) == cidrhost(data.aws_subnet.database.cidr_block, 0) &&
        alltrue([for range in local.vpc_ranges : cidrhost("${var.connection.onprem_private_ip}/${split("/", range)[1]}", 0) != cidrhost(range, 0)]),
        false,
      )
      error_message = "The AWS endpoint must be in the attached subnet. The on-premises endpoint must be outside every IPv4 address range of the VPC."
    }
    precondition {
      condition     = startswith(var.connection.customer_certificate_arn, "arn:aws:acm:${var.connection.region}:${local.account}:certificate/")
      error_message = "Use a customer gateway certificate in the same AWS region and account."
    }
    precondition {
      condition = try(alltrue(flatten([
        for gateway in compact([try(var.linux_router.lan_next_hop, null), try(var.linux_router.lan_backup.next_hop, null)]) : [
          for range in local.vpc_ranges : cidrhost("${gateway}/${split("/", range)[1]}", 0) != cidrhost(range, 0)
        ]
      ])), false)
      error_message = "Every routed LAN gateway must be outside every IPv4 address range of the VPC."
    }
  }
}

resource "aws_ec2_transit_gateway_vpc_attachment" "database" {
  region                                          = var.connection.region
  transit_gateway_id                              = aws_ec2_transit_gateway.database.id
  vpc_id                                          = var.connection.vpc_id
  subnet_ids                                      = [var.connection.subnet_id]
  transit_gateway_default_route_table_association = false
  transit_gateway_default_route_table_propagation = false
  ipv6_support                                    = "disable"
  tags                                            = local.tags
}

resource "aws_customer_gateway" "onprem" {
  region          = var.connection.region
  ip_address      = var.connection.customer_gateway_ip
  bgp_asn         = var.connection.customer_bgp_asn
  certificate_arn = var.connection.customer_certificate_arn
  type            = "ipsec.1"
  tags            = local.tags

  depends_on = [aws_ec2_transit_gateway.database]
}

resource "aws_vpn_connection" "database" {
  region              = var.connection.region
  transit_gateway_id  = aws_ec2_transit_gateway.database.id
  customer_gateway_id = aws_customer_gateway.onprem.id
  type                = "ipsec.1"
  static_routes_only  = false
  # Route-based tunnels must also carry the inside BGP sessions. The transit
  # tables, BGP filters and router firewall enforce the database host boundary.
  local_ipv4_network_cidr  = "0.0.0.0/0"
  remote_ipv4_network_cidr = "0.0.0.0/0"
  tunnel1_inside_cidr      = try(var.tunnel_inside_cidrs[0], null)
  tunnel2_inside_cidr      = try(var.tunnel_inside_cidrs[1], null)

  tunnel1_ike_versions                 = ["ikev2"]
  tunnel1_phase1_encryption_algorithms = ["AES256"]
  tunnel1_phase1_integrity_algorithms  = ["SHA2-256"]
  tunnel1_phase1_dh_group_numbers      = [19]
  tunnel1_phase2_encryption_algorithms = ["AES256"]
  tunnel1_phase2_integrity_algorithms  = ["SHA2-256"]
  tunnel1_phase2_dh_group_numbers      = [19]
  tunnel1_dpd_timeout_action           = "clear"
  tunnel2_ike_versions                 = ["ikev2"]
  tunnel2_phase1_encryption_algorithms = ["AES256"]
  tunnel2_phase1_integrity_algorithms  = ["SHA2-256"]
  tunnel2_phase1_dh_group_numbers      = [19]
  tunnel2_phase2_encryption_algorithms = ["AES256"]
  tunnel2_phase2_integrity_algorithms  = ["SHA2-256"]
  tunnel2_phase2_dh_group_numbers      = [19]
  tunnel2_dpd_timeout_action           = "clear"
  tags                                 = local.tags
}

resource "aws_ec2_transit_gateway_route_table" "endpoint" {
  for_each = toset(["vpc", "vpn"])

  region             = var.connection.region
  transit_gateway_id = aws_ec2_transit_gateway.database.id
  tags               = merge(local.tags, { Name = "${var.connection.connection_id}-${each.key}" })
}

locals {
  attachments = {
    vpc = { id = aws_ec2_transit_gateway_vpc_attachment.database.id, destination = local.aws_host }
    vpn = { id = aws_vpn_connection.database.transit_gateway_attachment_id, destination = local.onprem_host }
  }
}

resource "aws_ec2_transit_gateway_route_table_association" "endpoint" {
  for_each = local.attachments

  region                         = var.connection.region
  transit_gateway_attachment_id  = each.value.id
  transit_gateway_route_table_id = aws_ec2_transit_gateway_route_table.endpoint[each.key].id
  replace_existing_association   = false
}

resource "aws_ec2_transit_gateway_route" "endpoint" {
  for_each = local.attachments

  region                         = var.connection.region
  destination_cidr_block         = each.value.destination
  transit_gateway_attachment_id  = each.value.id
  transit_gateway_route_table_id = aws_ec2_transit_gateway_route_table.endpoint[each.key == "vpc" ? "vpn" : "vpc"].id
}

resource "aws_route" "onprem" {
  region                 = var.connection.region
  route_table_id         = var.connection.vpc_route_table_id
  destination_cidr_block = local.onprem_host
  transit_gateway_id     = aws_ec2_transit_gateway.database.id

  depends_on = [aws_ec2_transit_gateway_route_table_association.endpoint, aws_ec2_transit_gateway_route.endpoint]
}

locals {
  router = {
    vpn_id                = aws_vpn_connection.database.id
    permitted_import_cidr = local.aws_host
    permitted_export_cidr = local.onprem_host
    customer_asn          = var.connection.customer_bgp_asn
    aws_asn               = aws_ec2_transit_gateway.database.amazon_side_asn
    tunnels = [
      { endpoint = aws_vpn_connection.database.tunnel1_address, aws_inside = aws_vpn_connection.database.tunnel1_vgw_inside_address, customer_inside = aws_vpn_connection.database.tunnel1_cgw_inside_address },
      { endpoint = aws_vpn_connection.database.tunnel2_address, aws_inside = aws_vpn_connection.database.tunnel2_vgw_inside_address, customer_inside = aws_vpn_connection.database.tunnel2_cgw_inside_address },
    ]
  }
}
