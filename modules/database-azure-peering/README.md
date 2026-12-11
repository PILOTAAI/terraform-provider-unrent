# Dedicated Azure VNet peering for a database connection

This Terraform and OpenTofu module creates two dedicated VNets in one Azure subscription and connects them with
Azure-native VNet peering. Use the same Azure public cloud, two existing resource groups, nonoverlapping RFC 1918
IPv4 ranges, two planned static NIC addresses and one TCP database port. The module requires AzureRM 4.57.0.
[Azure VNet peering requirements](https://learn.microsoft.com/en-us/azure/virtual-network/virtual-network-manage-peering#requirements-and-constraints)

Each subnet receives its own network security group. It permits the exact endpoint pair and service port in either
direction and denies other traffic to or from the peer's subnet. The filters precede the Azure default rules.
Both filters are associated before the peering links are created, and the links are applied in sequence. The
peering settings disable forwarded traffic and remote gateway transit. Azure installs subnet routes for VNet
peering. The security groups restrict traffic over those routes to the selected hosts and port.
[Azure network security groups](https://learn.microsoft.com/en-us/azure/virtual-network/network-security-groups-overview)

Use the exported subnet IDs and IP addresses when placing the two servers. Each NIC must retain its configured
static private IP. The module leaves egress infrastructure to the customer. Provide explicit outbound connectivity
for the agents, such as a reviewed NAT gateway or firewall. Place each database NIC and VNet in the corresponding
enrolled provider connection's resource group for Unrent to observe the route. If the old VM cannot move to the new
VNet, provision the replacement and migrate via the database workflow.

Keep this topology in the same Terraform or OpenTofu workspace and enable backend state locking. Run a normal
refreshing plan after drift. Review whether the plan recreates a missing peering link, restores its settings or
repairs a security group. Apply the complete reviewed plan. A deleted Azure peering can remove both directions.
If a link exists outside this workspace, establish ownership before importing or changing it. During a security
group drift incident, inspect existing sessions as well as new connections because Azure's filters are stateful.
[AzureRM peering resource and import](https://raw.githubusercontent.com/hashicorp/terraform-provider-azurerm/v4.57.0/website/docs/r/virtual_network_peering.html.markdown)

Collect signed observations for both enrolled endpoints and run Unrent's source-bound check to verify the effective
route and database reachability. Verify the denied port and a non-selected host in a lab before relying on the
configuration. The peering checks do not establish geographic residency. Use this topology with an advisory
residency policy while its transit geography remains unverified.

## Reviewing an existing shared route table

For a topology owned outside this module, the managed repair reviews the exact `unrent-db-peer-hold` route
and every associated subnet. The table must carry the connection ownership tags, `unrent-db-route-repair=enabled`
and `unrent-db-shared-route-repair=enabled`. Each other association must belong to a tagged, single-subnet VNet
with disjoint IPv4 space and zero peerings. The review supports up to four other subnets and four VM NICs in
the connection's resource group per other subnet. Each NIC must independently keep an Azure system drop to the peer
after the hold is removed. The Console shows the checked subnets in the passkey review. Keep the Terraform or
OpenTofu state authoritative for table associations and unrelated routes. Review any plan that would recreate
the hold before applying it. Read the approved operation's state with `unrent_database_route_change` and
`provider_kind = "azure"`.

Managed shared-table writes are off by default. `DB_AZURE_SHARED_ROUTE_REPAIR=1` is for an authorized qualification
deployment until live Azure testing establishes that a concurrent association cannot bypass the reviewed write scope.
