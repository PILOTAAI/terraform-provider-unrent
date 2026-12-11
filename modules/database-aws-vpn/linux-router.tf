locals {
  router_tunnels = var.linux_router == null ? [] : [
    for i, tunnel in local.router.tunnels : merge(tunnel, {
      name       = "unrentvpn${i + 1}"
      xfrm_id    = 21501 + i
      remote_id  = var.linux_router.aws_certificate_ids[i]
      inside_net = try("${cidrhost("${tunnel.customer_inside}/30", 0)}/30", "")
    })
  ]
  router_config = var.linux_router == null ? null : merge(var.linux_router, local.router, {
    tunnels       = local.router_tunnels
    onprem_ip     = var.connection.onprem_private_ip
    aws_ip        = var.connection.aws_private_ip
    lan_match     = var.linux_router.lan_backup == null ? jsonencode(var.linux_router.lan_interface) : "@database_lan"
    template_path = "${path.module}/router"
  })
  router_files = var.linux_router == null ? [] : concat([
    {
      path        = "/etc/swanctl/swanctl.conf"
      permissions = "0600"
      content     = templatefile("${local.router_config.template_path}/swanctl.conf.tftpl", local.router_config)
    },
    {
      path    = "/etc/frr/frr.conf"
      owner   = "frr:frr"
      defer   = true
      content = templatefile("${local.router_config.template_path}/frr.conf.tftpl", local.router_config)
    },
    {
      path    = "/etc/frr/daemons"
      owner   = "root:frr"
      defer   = true
      content = <<-DAEMONS
        zebra=yes
        bgpd=yes
        vtysh_enable=yes
        zebra_options="-A 127.0.0.1 -P 0"
        bgpd_options="-A 127.0.0.1 -P 0"
      DAEMONS
    },
    {
      path    = "/etc/unrent/vpn/router.nft"
      content = templatefile("${local.router_config.template_path}/router.nft.tftpl", local.router_config)
    },
    {
      path    = "/etc/systemd/system/unrent-db-vpn.service"
      content = templatefile("${local.router_config.template_path}/unrent-db-vpn.service.tftpl", local.router_config)
    },
    {
      path    = "/etc/systemd/system/unrent-db-vpn-repair.service"
      content = file("${local.router_config.template_path}/unrent-db-vpn-repair.service")
    },
    {
      path    = "/etc/systemd/system/unrent-db-vpn-verify.service"
      content = file("${local.router_config.template_path}/unrent-db-vpn-verify.service")
    },
    {
      path        = "/usr/local/lib/unrent/verify-db-vpn-routes.py"
      permissions = "0444"
      content     = file("${local.router_config.template_path}/verify-routes.py")
    },
    {
      path        = "/etc/unrent/vpn/route-observation.json"
      permissions = "0444"
      content = jsonencode({
        aws_ip        = local.router_config.aws_ip
        onprem_ip     = local.router_config.onprem_ip
        database_port = local.router_config.database_port
        lan = concat([{
          interface = local.router_config.lan_interface
          gateway   = local.router_config.lan_next_hop
          }], local.router_config.lan_backup == null ? [] : [{
          interface = local.router_config.lan_backup.interface
          gateway   = local.router_config.lan_backup.next_hop
        }])
        tunnels = [for tunnel in local.router_tunnels : {
          interface = tunnel.name
          gateway   = tunnel.aws_inside
        }]
      })
    },
    {
      path    = "/etc/systemd/system/frr.service.d/50-unrent-db-vpn.conf"
      content = "[Unit]\nRequires=unrent-db-vpn.service strongswan.service\nAfter=unrent-db-vpn.service strongswan.service\n"
    },
    {
      path    = "/etc/systemd/system/strongswan.service.d/50-unrent-db-vpn.conf"
      content = "[Unit]\nRequires=unrent-db-vpn.service\nAfter=unrent-db-vpn.service\n"
    },
    ], flatten([
      for tunnel in local.router_tunnels : [
        {
          path    = "/etc/systemd/network/20-${tunnel.name}.netdev"
          content = "[NetDev]\nName=${tunnel.name}\nKind=xfrm\nMTUBytes=1390\n[Xfrm]\nInterfaceId=${tunnel.xfrm_id}\nIndependent=yes\n"
        },
        {
          path    = "/etc/systemd/network/20-${tunnel.name}.network"
          content = "[Match]\nName=${tunnel.name}\n[Link]\nRequiredForOnline=no\n[Network]\nAddress=${tunnel.customer_inside}/30\nLinkLocalAddressing=no\nIPv6AcceptRA=no\n"
        }
      ]
  ]))
}
