# AWS Site-to-Site VPN for one database path

This Terraform and OpenTofu module creates the AWS side of a certificate-authenticated, two-tunnel IPsec VPN with
BGP for one AWS host and one on-premises host. The module can also generate the configuration for a dedicated Linux
router. It requires AWS provider 6.15.0 and a CLI compatible with the pinned provider.

Use a dedicated VPC subnet route table with a single explicit subnet association. Tag that table with
`unrent-org` and `unrent-db-connection`. Supply distinct RFC 1918 host addresses. The AWS address must be inside that
subnet. The on-premises address must be outside all primary and secondary IPv4 ranges in the VPC.

Provide a fixed public IPv4 address for the customer gateway and an ACM private certificate ARN from the gateway's
own subordinate CA in the same account and region. Use a subordinate CA dedicated to this trust boundary because
AWS accepts certificates with the same chain during rotation. Keep private keys on the router or its key manager.
The module accepts certificate identifiers and exports endpoint and peering metadata.
[AWS certificate authentication](https://docs.aws.amazon.com/vpn/latest/s2svpn/vpn-tunnel-authentication-options.html)

The dedicated Transit Gateway starts with automatic association and propagation disabled. Each attachment has its
own route table with one `/32` route to the opposite endpoint. The VPC route table receives one `/32` route to the
gateway. The router should import and export only the prefixes in `output.router`. The route-based IKE selectors
include the BGP session addresses. The route tables and firewalls enforce the database traffic boundary. For an
existing deployment, review the selector change and schedule a maintenance window before applying it.
[AWS route-based VPN traffic selectors](https://docs.aws.amazon.com/vpn/latest/s2svpn/tunnel-configure.html)

## Provision a Linux router

1. Apply the AWS module first. AWS allocates the BGP interface subnets unless you reserve two distinct link-local
   `/30` ranges using `tunnel_inside_cidrs`. Obtain the exact gateway certificate common name for each tunnel from its AWS
   certificate VPN configuration. Use the tunnel ordering in `output.router`. Specify the customer certificate's
   DNS SAN as `customer_certificate_id` or its single common name as `CN=...`. Specify the two AWS common names
   without `CN=`. Copy the verified AWS tunnel CA certificate from trusted provisioning material.
   [AWS strongSwan certificate configuration](https://github.com/aws-samples/vpn-gateway-strongswan/blob/main/vpn-gateway-strongswan.yml)
2. Set `linux_router` to those certificate identities, the LAN interface and the one TCP database port.
   For a database behind a private LAN gateway, set `lan_next_hop` to that gateway's on-link RFC 1918 address on the
   named interface. The gateway must be outside the attached AWS VPC. FRR installs the same exact database /32 via
   that next hop and advertises the route only while installed. Set `lan_backup = { interface = "ens5", next_hop = "10.22.1.1" }`
   to add a standby link through a distinct on-link private gateway. FRR prefers the primary route when installed
   and selects the standby when the primary link route withdraws. Both interfaces use the same host and database
   port firewall rules. This covers link or route loss. Gateway failures with the link still up require separate
   monitoring. Configure the return path through the VPN router
   without translating either database address. Export `linux_router_cloud_init` as raw user data for a fresh, dedicated Ubuntu 24.04 router
   image with cloud-init, systemd-networkd, charon-systemd, strongswan-swanctl, FRR, nftables and iproute2. Stage the
   router certificate in `/etc/swanctl/x509/router.pem`, its root-only private key in
   `/etc/swanctl/private/router-key.pem`, and the verified AWS CA in `/etc/swanctl/x509ca/aws-vpn-ca.pem` before boot
   via the customer's secret provisioning process. Include any required CA chain files in `x509ca`. The user data
   contains public routing and certificate identity metadata. Supply it only to the intended appliance.
   [FRRouting static routes and administrative distance](https://docs.frrouting.org/en/stable-10.7/static.html)
3. Use a standalone router with systemd-networkd managing its links and no existing FRR or strongSwan configuration.
   The user data owns both daemons' configuration and the router's forwarding policy. Keep the host's management
   firewall in place and allow the two AWS IKE endpoints over UDP 500 and 4500. Avoid a firewall service that flushes
   all nftables tables after the router policy loads. Set the on-premises host's route to the AWS host through this
   router. Permit the selected TCP connection in the VPC security groups and endpoint firewalls.
4. Check for two IKE and two BGP sessions, then collect fresh signed observations from both Unrent agents and run a
   source-bound `site_vpn` check. Exercise loss of each tunnel and confirm recovery with a test workload before
   production use. The BGP hold timer governs route withdrawal. Both tunnels terminate on one router.

The generated policy uses one XFRM interface per tunnel, filters both BGP sessions to the exact host prefixes, and
allows forwarded database traffic only between the configured LAN and an XFRM interface. FRR owns the exact local
host route and a high-distance discard route for the AWS host. A usable BGP path takes precedence over the discard
route. If both tunnels lose their path, the router drops traffic to the AWS host instead of using its WAN default.
Cloud-init provisions a new router at boot. Changes to its LAN, port, or certificate bindings require a reviewed
appliance reconfiguration or replacement.
[strongSwan XFRM interfaces](https://docs.strongswan.org/docs/latest/features/routeBasedVpn.html)
[FRR static routes](https://docs.frrouting.org/en/stable-8.4/static.html)
[FRR BGP policy](https://docs.frrouting.org/en/stable-8.4/bgp.html)

Other router types can use the exported metadata and configure both IKEv2 tunnels with AES256, SHA2-256 and
DH group 19. Router redundancy, managed relays and transit geography require separate evidence. Use this topology
with an advisory residency policy while its tunnel geography remains unverified.

On a dedicated Linux router with both services already running, run `systemctl start unrent-db-vpn-repair.service`. It validates and reapplies the generated nftables table in one transaction. A failed firewall reload stops the repair before FRR reloads the saved BGP configuration. The repair returns success after two consecutive matching observations confirm the approved forwarding paths. If the routes have not converged within 20 seconds of verification, the service fails and leaves the approved firewall loaded. Check the BGP sessions and the verifier's journal before retrying. [FRR operations](https://docs.frrouting.org/en/latest/setup.html#operations) · [nftables command reference](https://netfilter.org/projects/nftables/manpage.html).

Run `systemctl start unrent-db-vpn-verify.service` after BGP converges. The service asks Linux which exact host route it would select for TCP traffic in both directions and over every declared ingress interface. It requires an approved egress and gateway and refuses default routes, blackholes, and ambiguous next hops. The service sends no packets. Its result covers this router's kernel only. Tunnel health, remote endpoint identity, and geographic transit require separate evidence. [Linux route lookup](https://man7.org/linux/man-pages/man8/ip-route.8.html)

The verifier brackets the lookups with reads of the IPv4 routing rules. The rules must stay stable during verification. Rules that depend on a client port range, packet mark or service class require a separate review because they can divert traffic that matches the database endpoint. [Linux routing policy rules](https://man7.org/linux/man-pages/man8/ip-rule.8.html)
