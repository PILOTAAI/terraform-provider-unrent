mock_provider "aws" {
  mock_data "aws_caller_identity" {
    defaults = { account_id = "123456789012" }
  }

  mock_data "aws_vpc" {
    defaults = {
      owner_id            = "123456789012"
      cidr_block          = "10.10.0.0/16"
      main_route_table_id = "rtb-11111111111111111"
      cidr_block_associations = [{
        association_id = "vpc-cidr-assoc-11111111111111111"
        cidr_block     = "10.30.0.0/16"
        state          = "associated"
      }]
    }
  }

  mock_data "aws_subnet" {
    defaults = {
      owner_id   = "123456789012"
      vpc_id     = "vpc-11111111111111111"
      cidr_block = "10.10.1.0/24"
    }
  }

  mock_data "aws_route_table" {
    defaults = {
      owner_id = "123456789012"
      vpc_id   = "vpc-11111111111111111"
      tags     = { "unrent-org" = "org_aaaaaaaaaaaaaaaa", "unrent-db-connection" = "cni_aaaaaaaaaaaaaaaaaaaa" }
      associations = [{
        main                       = false
        subnet_id                  = "subnet-11111111111111111"
        route_table_id             = "rtb-22222222222222222"
        route_table_association_id = "rtbassoc-11111111111111111"
        gateway_id                 = ""
      }]
    }
  }

  mock_resource "aws_vpn_connection" {
    defaults = {
      tunnel1_address            = "1.1.1.1"
      tunnel2_address            = "1.0.0.1"
      tunnel1_vgw_inside_address = "169.254.40.1"
      tunnel1_cgw_inside_address = "169.254.40.2"
      tunnel2_vgw_inside_address = "169.254.41.1"
      tunnel2_cgw_inside_address = "169.254.41.2"
    }
  }
}

variables {
  connection = {
    org_id                   = "org_aaaaaaaaaaaaaaaa"
    connection_id            = "cni_aaaaaaaaaaaaaaaaaaaa"
    region                   = "eu-west-2"
    vpc_id                   = "vpc-11111111111111111"
    subnet_id                = "subnet-11111111111111111"
    vpc_route_table_id       = "rtb-22222222222222222"
    aws_private_ip           = "10.10.1.25"
    onprem_private_ip        = "10.20.1.25"
    customer_gateway_ip      = "8.8.4.4"
    customer_bgp_asn         = 64513
    customer_certificate_arn = "arn:aws:acm:eu-west-2:123456789012:certificate/aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
  }
}

run "isolated_certificate_vpn" {
  command = apply

  assert {
    condition = alltrue([
      aws_ec2_transit_gateway.database.default_route_table_association == "disable",
      aws_ec2_transit_gateway.database.default_route_table_propagation == "disable",
      !aws_ec2_transit_gateway_vpc_attachment.database.transit_gateway_default_route_table_propagation,
      !aws_ec2_transit_gateway_vpc_attachment.database.transit_gateway_default_route_table_association,
      aws_ec2_transit_gateway_vpc_attachment.database.ipv6_support == "disable",
      alltrue([for assoc in values(aws_ec2_transit_gateway_route_table_association.endpoint) : !assoc.replace_existing_association]),
      length(aws_ec2_transit_gateway_route_table.endpoint) == 2,
      aws_ec2_transit_gateway_route_table_association.endpoint["vpn"].transit_gateway_attachment_id == aws_vpn_connection.database.transit_gateway_attachment_id,
      aws_ec2_transit_gateway_route_table_association.endpoint["vpc"].transit_gateway_attachment_id == aws_ec2_transit_gateway_vpc_attachment.database.id,
    ])
    error_message = "The VPN must have its own routing domain and must not propagate learned prefixes or replace an existing association."
  }

  assert {
    condition = alltrue([
      aws_customer_gateway.onprem.certificate_arn == var.connection.customer_certificate_arn,
      !aws_vpn_connection.database.static_routes_only,
      aws_vpn_connection.database.local_ipv4_network_cidr == "0.0.0.0/0",
      aws_vpn_connection.database.remote_ipv4_network_cidr == "0.0.0.0/0",
      contains(aws_vpn_connection.database.tunnel1_ike_versions, "ikev2"),
      length(aws_vpn_connection.database.tunnel1_ike_versions) == 1,
      contains(aws_vpn_connection.database.tunnel2_ike_versions, "ikev2"),
      length(aws_vpn_connection.database.tunnel2_ike_versions) == 1,
      aws_ec2_transit_gateway_route.endpoint["vpc"].destination_cidr_block == "10.10.1.25/32",
      aws_ec2_transit_gateway_route.endpoint["vpn"].destination_cidr_block == "10.20.1.25/32",
      aws_ec2_transit_gateway_route.endpoint["vpc"].transit_gateway_route_table_id == aws_ec2_transit_gateway_route_table.endpoint["vpn"].id,
      aws_ec2_transit_gateway_route.endpoint["vpn"].transit_gateway_route_table_id == aws_ec2_transit_gateway_route_table.endpoint["vpc"].id,
      aws_route.onprem.destination_cidr_block == "10.20.1.25/32",
      aws_route.onprem.route_table_id == var.connection.vpc_route_table_id,
      output.router.permitted_import_cidr == "10.10.1.25/32",
      output.router.permitted_export_cidr == "10.20.1.25/32",
    ])
    error_message = "Both certificate-authenticated BGP tunnels must use IKEv2 and only the selected host routes."
  }
}

run "reject_shared_inside_network" {
  command = plan
  variables {
    tunnel_inside_cidrs = ["169.254.40.0/30", "169.254.40.0/30"]
  }
  expect_failures = [var.tunnel_inside_cidrs]
}

run "provision_linux_router" {
  command = apply
  plan_options {
    replace = [aws_vpn_connection.database]
  }

  variables {
    linux_router = {
      lan_interface           = "ens4"
      database_port           = 5432
      customer_certificate_id = "router.example.org"
      aws_certificate_ids     = ["aws-first.example.org", "aws-second.example.org"]
    }
  }

  assert {
    condition = alltrue([
      startswith(output.linux_router_cloud_init, "#cloud-config\n"),
      strcontains(output.linux_router_cloud_init, "ip prefix-list aws-host seq 10 permit 10.10.1.25/32"),
      strcontains(output.linux_router_cloud_init, "ip prefix-list site-host seq 10 permit 10.20.1.25/32"),
      strcontains(output.linux_router_cloud_init, "ip route 10.20.1.25/32 ens4"),
      strcontains(output.linux_router_cloud_init, "ip route 10.10.1.25/32 Null0 254"),
      !strcontains(output.linux_router_cloud_init, "ip route replace"),
      strcontains(output.linux_router_cloud_init, "neighbor 169.254.40.1 prefix-list aws-host in"),
      strcontains(output.linux_router_cloud_init, "neighbor 169.254.41.1 prefix-list site-host out"),
      strcontains(output.linux_router_cloud_init, "remote_addrs = 1.0.0.1"),
      strcontains(output.linux_router_cloud_init, "id = CN=aws-second.example.org"),
      strcontains(output.linux_router_cloud_init, "iifname \"ens4\" oifname @tunnels"),
      strcontains(output.linux_router_cloud_init, "hook forward priority filter; policy drop;"),
      strcontains(output.linux_router_cloud_init, "ExecReload=/usr/sbin/nft --check --file /etc/unrent/vpn/router.nft\n"),
      strcontains(output.linux_router_cloud_init, "ExecReload=/usr/sbin/nft --file /etc/unrent/vpn/router.nft\n"),
      strcontains(one([for entry in yamldecode(output.linux_router_cloud_init).write_files : entry.content
        if entry.path == "/etc/systemd/system/unrent-db-vpn-repair.service"]),
      "ExecStart=/usr/bin/systemctl reload unrent-db-vpn.service\nExecStart=/usr/bin/systemctl reload frr.service\nExecStart=/usr/bin/systemctl restart unrent-db-vpn-verify.service"),
      strcontains(one([for entry in yamldecode(output.linux_router_cloud_init).write_files : entry.content
      if entry.path == "/etc/systemd/system/unrent-db-vpn-verify.service"]), "RestrictAddressFamilies=AF_NETLINK AF_UNIX"),
      jsondecode(one([for entry in yamldecode(output.linux_router_cloud_init).write_files : entry.content
      if entry.path == "/etc/unrent/vpn/route-observation.json"])).tunnels[1].gateway == "169.254.41.1",
      !strcontains(output.linux_router_cloud_init, "flush ruleset"),
      strcontains(output.linux_router_cloud_init, "meta l4proto tcp ct original proto-dst 5432 ct state { new, established } accept"),
      strcontains(output.linux_router_cloud_init, "tcp option maxseg size > 1350 tcp option maxseg size set 1350"),
      strcontains(output.linux_router_cloud_init, "bgpd_options=\"-A 127.0.0.1 -P 0\""),
    ])
    error_message = "Cloud-init must configure both certificate-authenticated BGP peers and restrict forwarding to the selected database path."
  }
}

run "provision_routed_database_lan" {
  command = apply
  variables {
    linux_router = {
      lan_interface           = "ens4"
      lan_next_hop            = "10.21.1.1"
      database_port           = 5432
      customer_certificate_id = "router.example.org"
      aws_certificate_ids     = ["aws-first.example.org", "aws-second.example.org"]
    }
  }
  assert {
    condition = alltrue([
      strcontains(output.linux_router_cloud_init, "ip route 10.20.1.25/32 10.21.1.1 ens4\n"),
      strcontains(output.linux_router_cloud_init, "ip route 10.10.1.25/32 Null0 254"),
      strcontains(output.linux_router_cloud_init, "ip prefix-list site-host seq 10 permit 10.20.1.25/32"),
      !strcontains(output.linux_router_cloud_init, "network 10.21.1.1"),
    ])
    error_message = "The routed LAN must advertise only the on-premises database host, via its private gateway on the LAN interface."
  }
}

run "reject_routed_database_with_public_gateway" {
  command = plan
  variables {
    linux_router = {
      lan_interface           = "ens4"
      lan_next_hop            = "8.8.8.8"
      database_port           = 5432
      customer_certificate_id = "router.example.org"
      aws_certificate_ids     = ["aws-first.example.org", "aws-second.example.org"]
    }
  }
  expect_failures = [var.linux_router]
}

run "provision_redundant_database_lan" {
  command = apply
  variables {
    linux_router = {
      lan_interface = "ens4"
      lan_next_hop  = "10.21.1.1"
      lan_backup = {
        interface = "ens5"
        next_hop  = "10.22.1.1"
      }
      database_port           = 5432
      customer_certificate_id = "router.example.org"
      aws_certificate_ids     = ["aws-first.example.org", "aws-second.example.org"]
    }
  }
  assert {
    condition = alltrue([
      strcontains(output.linux_router_cloud_init, "ip route 10.20.1.25/32 10.21.1.1 ens4\n"),
      strcontains(output.linux_router_cloud_init, "ip route 10.20.1.25/32 10.22.1.1 ens5 200\n"),
      strcontains(output.linux_router_cloud_init, "elements = { \"ens4\", \"ens5\" }"),
      strcontains(output.linux_router_cloud_init, "iifname @database_lan oifname @tunnels"),
      strcontains(output.linux_router_cloud_init, "iifname @tunnels oifname @database_lan"),
      strcontains(output.linux_router_cloud_init, "--interface=ens4:degraded --interface=ens5:degraded --any"),
    ])
    error_message = "A redundant LAN must preserve the exact database route and TCP forwarding policy on both links."
  }
}

run "reject_backup_using_same_lan_interface" {
  command = plan
  variables {
    linux_router = {
      lan_interface           = "ens4"
      lan_next_hop            = "10.21.1.1"
      lan_backup              = { interface = "ens4", next_hop = "10.22.1.1" }
      database_port           = 5432
      customer_certificate_id = "router.example.org"
      aws_certificate_ids     = ["aws-first.example.org", "aws-second.example.org"]
    }
  }
  expect_failures = [var.linux_router]
}

run "reject_backup_gateway_inside_an_aws_vpc_range" {
  command = plan
  variables {
    linux_router = {
      lan_interface           = "ens4"
      lan_backup              = { interface = "ens5", next_hop = "10.30.1.25" }
      database_port           = 5432
      customer_certificate_id = "router.example.org"
      aws_certificate_ids     = ["aws-first.example.org", "aws-second.example.org"]
    }
  }
  expect_failures = [aws_ec2_transit_gateway.database]
}

run "reject_routed_database_with_gateway_inside_aws_vpc" {
  command = plan
  variables {
    linux_router = {
      lan_interface           = "ens4"
      lan_next_hop            = "10.30.1.25"
      database_port           = 5432
      customer_certificate_id = "router.example.org"
      aws_certificate_ids     = ["aws-first.example.org", "aws-second.example.org"]
    }
  }
  expect_failures = [aws_ec2_transit_gateway.database]
}

run "reject_router_config_injection" {
  command = plan
  variables {
    linux_router = {
      lan_interface           = "ens4"
      database_port           = 5432
      customer_certificate_id = "router.example.org"
      aws_certificate_ids     = ["aws-first.example.org", "%any"]
    }
  }
  expect_failures = [var.linux_router]
}

run "reject_route_keyword_instead_of_lan_interface" {
  command = plan
  variables {
    linux_router = {
      lan_interface           = "Null0"
      database_port           = 5432
      customer_certificate_id = "router.example.org"
      aws_certificate_ids     = ["aws-first.example.org", "aws-second.example.org"]
    }
  }
  expect_failures = [var.linux_router]
}

run "reject_unscoped_association" {
  command = plan

  override_data {
    target = data.aws_route_table.database
    values = {
      associations = [{
        main                       = true
        subnet_id                  = ""
        route_table_id             = "rtb-22222222222222222"
        route_table_association_id = "rtbassoc-11111111111111111"
        gateway_id                 = ""
      }]
    }
  }

  expect_failures = [aws_ec2_transit_gateway.database]
}

run "reject_unowned_route_table" {
  command = plan

  override_data {
    target = data.aws_route_table.database
    values = { owner_id = "000000000000" }
  }

  expect_failures = [aws_ec2_transit_gateway.database]
}

run "reject_overlapping_secondary_vpc_range" {
  command = plan

  override_data {
    target = data.aws_vpc.database
    values = {
      cidr_block_associations = [{
        association_id = "vpc-cidr-assoc-11111111111111111"
        cidr_block     = "10.20.0.0/16"
        state          = "associated"
      }]
    }
  }

  expect_failures = [aws_ec2_transit_gateway.database]
}
